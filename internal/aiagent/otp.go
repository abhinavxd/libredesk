package aiagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/redis/go-redis/v9"
)

const (
	otpPendingKeyPrefix  = "ai:otp:pending:"
	otpVerifiedKeyPrefix = "ai:otp:verified:"
	otpSendsKeyPrefix    = "ai:otp:sends:"
	otpAddressKeyPrefix  = "ai:otp:address-sends:"

	otpPendingTTL  = 10 * time.Minute
	otpVerifiedTTL = 30 * time.Minute

	otpMaxAttempts = 3
	// otpMaxSends is the per-address nag limit; otpMaxConvSends bounds total outbound mail for the
	// conversation, since set_contact_email lets the customer switch to a fresh address at will.
	otpMaxSends     = 3
	otpMaxConvSends = 6

	// otpMaxAddressSends caps codes per address across all conversations, because each new chat gets a fresh conversation budget.
	otpMaxAddressSends   = 5
	otpAddressSendWindow = time.Hour
)

var errOTPSendLimit = errors.New("verification email limit reached")

// storePendingOTPScript keeps the previous code when any limit is reached and counts an address attempt only after saving the new code.
var storePendingOTPScript = redis.NewScript(`
for i = 1, 3 do
	if tonumber(redis.call('GET', KEYS[i]) or '0') >= tonumber(ARGV[i]) then
		return 0
	end
end
redis.call('SET', KEYS[4], ARGV[4], 'EX', ARGV[5])
if redis.call('INCR', KEYS[3]) == 1 then
	redis.call('EXPIRE', KEYS[3], ARGV[6])
end
return 1
`)

// checkOTPScript matches the pending code and, on match, stores the attested email as the verified
// value, all in one step. Returns 1 on match, 0 on miss/expiry, -1 on corrupt data (key cleared).
var checkOTPScript = redis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then
	return 0
end
local ok, p = pcall(cjson.decode, raw)
if not ok or type(p) ~= 'table' then
	redis.call('DEL', KEYS[1])
	return -1
end
if type(p.email) ~= 'string' or p.email == '' then
	redis.call('DEL', KEYS[1])
	return 0
end
if p.code == ARGV[1] then
	redis.call('DEL', KEYS[1])
	redis.call('SET', KEYS[2], p.email, 'EX', ARGV[3])
	return 1
end
p.attempts = (p.attempts or 0) + 1
if p.attempts >= tonumber(ARGV[2]) then
	redis.call('DEL', KEYS[1])
else
	redis.call('SET', KEYS[1], cjson.encode(p), 'KEEPTTL')
end
return 0
`)

// incrOTPSendsScript increments the send counter and sets its TTL on first increment.
var incrOTPSendsScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then
	redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return n
`)

// pendingOTP is the JSON stored at otpPendingKeyPrefix while a code awaits entry.
type pendingOTP struct {
	Code     string `json:"code"`
	Email    string `json:"email"`
	Attempts int    `json:"attempts"`
}

func otpPendingKey(convUUID string) string  { return otpPendingKeyPrefix + convUUID }
func otpVerifiedKey(convUUID string) string { return otpVerifiedKeyPrefix + convUUID }

func normalizeOTPEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// otpSendsKey scopes the send budget to one address so correcting a mistyped email gets a fresh one.
func otpSendsKey(convUUID, email string) string {
	return otpSendsKeyPrefix + convUUID + ":" + normalizeOTPEmail(email)
}

func otpConvSendsKey(convUUID string) string { return otpSendsKeyPrefix + convUUID }

// isContactVerified accepts channel verification or a current OTP for this conversation and email.
func (m *Manager) isContactVerified(conv cmodels.Conversation) bool {
	if isChannelVerified(conv) {
		return true
	}
	return m.isConversationVerified(conv.UUID, conv.Contact.Email.String)
}

// isConversationVerified holds the invariant "verified == the contact's current email is the one
// proven by OTP": the verified value stores the attested address, and a contact email rebound
// after verification (from this or any sibling conversation) no longer matches.
func (m *Manager) isConversationVerified(convUUID, contactEmail string) bool {
	email := normalizeOTPEmail(contactEmail)
	if email == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	v, err := m.redis.Get(ctx, otpVerifiedKey(convUUID)).Result()
	if err != nil {
		if err != redis.Nil {
			m.lo.Error("error reading otp verified key", "conversation_uuid", convUUID, "error", err)
		}
		return false
	}
	return v == email
}

// clearConversationVerified drops the verified flag and any pending code so a changed email must be
// verified afresh.
func (m *Manager) clearConversationVerified(convUUID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return m.redis.Del(ctx, otpVerifiedKey(convUUID), otpPendingKey(convUUID)).Err()
}

// incrOTPSends records a code that was actually emailed against both the address and conversation budgets.
func (m *Manager) incrOTPSends(convUUID, email string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ttl := int(otpVerifiedTTL.Seconds())
	if err := incrOTPSendsScript.Run(ctx, m.redis, []string{otpSendsKey(convUUID, email)}, ttl).Err(); err != nil {
		return err
	}
	return incrOTPSendsScript.Run(ctx, m.redis, []string{otpConvSendsKey(convUUID)}, ttl).Err()
}

// storePendingOTP reserves one attempt across chats immediately before handing a prepared email to the transport.
func (m *Manager) storePendingOTP(convUUID, code, email string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, err := json.Marshal(pendingOTP{Code: code, Email: normalizeOTPEmail(email)})
	if err != nil {
		return err
	}
	keys := []string{
		otpSendsKey(convUUID, email),
		otpConvSendsKey(convUUID),
		otpAddressKeyPrefix + normalizeOTPEmail(email),
		otpPendingKey(convUUID),
	}
	stored, err := storePendingOTPScript.Run(ctx, m.redis, keys,
		otpMaxSends, otpMaxConvSends, otpMaxAddressSends, b, int(otpPendingTTL.Seconds()), int(otpAddressSendWindow.Seconds())).Int()
	if err != nil {
		return err
	}
	if stored == 0 {
		return errOTPSendLimit
	}
	return nil
}

// checkPendingOTP matches code against the pending code and, on match, marks the conversation
// verified atomically; the pending key is cleared on match, expiry, or the attempt cap.
func (m *Manager) checkPendingOTP(convUUID, code string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := checkOTPScript.Run(ctx, m.redis,
		[]string{otpPendingKey(convUUID), otpVerifiedKey(convUUID)},
		code, otpMaxAttempts, int(otpVerifiedTTL.Seconds())).Int()
	if err != nil {
		return false, err
	}
	switch res {
	case 1:
		return true, nil
	case -1:
		return false, fmt.Errorf("corrupt pending otp for conversation %s", convUUID)
	default:
		return false, nil
	}
}

// WhatsApp identifies contacts by phone. Livechat requires a signed login, even after a visitor becomes a contact.
func isChannelVerified(conv cmodels.Conversation) bool {
	if conv.Contact.Type != umodels.UserTypeContact {
		return false
	}
	return conv.InboxChannel == inbox.ChannelWhatsApp ||
		(conv.InboxChannel == inbox.ChannelLiveChat && conv.Contact.ExternalUserID.String != "")
}

// generateOTP returns a random 6-digit numeric code.
func generateOTP() (string, error) {
	return stringutil.RandomNumeric(6)
}

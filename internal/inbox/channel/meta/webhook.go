package meta

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// WebhookPayload is a Messenger Platform delivery. Meta batches events of several pages or
// accounts in one delivery.
type WebhookPayload struct {
	// Object is "page" for Messenger and "instagram" for Instagram.
	Object string  `json:"object"`
	Entry  []Entry `json:"entry"`
}

// Entry holds the events of one page (Messenger) or Instagram account.
type Entry struct {
	ID        string      `json:"id"`
	Time      int64       `json:"time"`
	Messaging []Messaging `json:"messaging"`
}

// Messaging is one event between a person and the page.
type Messaging struct {
	Sender    Party     `json:"sender"`
	Recipient Party     `json:"recipient"`
	Timestamp int64     `json:"timestamp"`
	Message   *Message  `json:"message"`
	Postback  *Postback `json:"postback"`
}

type Party struct {
	ID string `json:"id"`
}

// Message is a message sent to, or from (echo), the page.
type Message struct {
	MID           string       `json:"mid"`
	Text          string       `json:"text"`
	IsEcho        bool         `json:"is_echo"`
	IsDeleted     bool         `json:"is_deleted"`
	IsUnsupported bool         `json:"is_unsupported"`
	Attachments   []Attachment `json:"attachments"`
	QuickReply    *struct {
		Payload string `json:"payload"`
	} `json:"quick_reply"`
}

// Attachment is a file, location or shared content in a message.
type Attachment struct {
	Type    string `json:"type"`
	Payload struct {
		URL         string `json:"url"`
		Title       string `json:"title"`
		Coordinates *struct {
			Lat  float64 `json:"lat"`
			Long float64 `json:"long"`
		} `json:"coordinates"`
	} `json:"payload"`
}

// Postback is a tap on a button the page sent.
type Postback struct {
	MID     string `json:"mid"`
	Title   string `json:"title"`
	Payload string `json:"payload"`
}

// ChannelForObject maps a delivery's object to its channel.
func ChannelForObject(object string) string {
	switch object {
	case "page":
		return ChannelMessenger
	case "instagram":
		return ChannelInstagram
	}
	return ""
}

// VerifySignature checks the X-Hub-Signature-256 header against the app secret.
func VerifySignature(body []byte, header, appSecret string) bool {
	if appSecret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

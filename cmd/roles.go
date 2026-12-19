package main

import (
	"fmt"
	"strconv"

	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/role"
	"github.com/abhinavxd/libredesk/internal/role/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// handleGetRoles returns all roles
func handleGetRoles(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	roles, err := app.role.GetAll()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(roles)
}

// handleGetRole returns a single role
func handleGetRole(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	role, err := app.role.Get(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(role)
}

// handleDeleteRole deletes a role
func handleDeleteRole(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	role, err := app.role.Get(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	userIDs, _ := app.user.GetUserIDsByRole(id)
	if err := app.role.Delete(id); err != nil {
		return sendErrorEnvelope(r, err)
	}

	app.activityLog.Record(almodels.RoleDeleted, activityActor(r), almodels.TargetRole, id, "activityLog.roleDeleted",
		"roleName", role.Name,
		"roleId", fmt.Sprintf("#%d", id))

	app.user.InvalidateAllAgentCache()

	for _, uid := range userIDs {
		app.wsHub.KickUser(uid)
	}

	return r.SendEnvelope(true)
}

// handleCreateRole creates a new role
func handleCreateRole(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req = models.Role{}
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	createdRole, err := app.role.Create(req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(createdRole)
}

// handleUpdateRole updates a role
func handleUpdateRole(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		ip    = httputil.ClientIP(r.RequestCtx, app.clientIPHeader)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
		req   = models.Role{}
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	// Get old role before update to compare permissions.
	oldRole, err := app.role.Get(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	updatedRole, err := app.role.Update(id, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	added, removed := role.ComparePermissions(oldRole.Permissions, updatedRole.Permissions)
	if len(added) > 0 || len(removed) > 0 {
		app.user.InvalidateAllAgentCache()

		if len(removed) > 0 {
			userIDs, err := app.user.GetUserIDsByRole(updatedRole.ID)
			if err == nil {
				for _, id := range userIDs {
					app.wsHub.KickUser(id)
				}
			}
		}

		if err := app.activityLog.RolePermissionsChanged(auser.ID, auser.Email, ip, updatedRole.ID, updatedRole.Name, added, removed); err != nil {
			app.lo.Error("error creating activity log", "error", err)
		}
	}

	return r.SendEnvelope(updatedRole)
}

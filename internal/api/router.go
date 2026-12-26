package api

import (
	"context"
	"errors"
	"log"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	internalapi "rqark-data-cloud/internal/api/internal"
	"rqark-data-cloud/internal/config"
	"rqark-data-cloud/internal/middlewares"
	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/service"
	"rqark-data-cloud/internal/utils"
)

// APIRouter registers every route of the service.
func APIRouter(r *gin.Engine) {
	r.Use(middlewares.Device(RecordDeviceSeen))
	PingRouter(r)
	VersionRouter(r)
	SwaggerRouter(r)
	SystemRouter(r)
	AuthRouter(r)
	UsersRouter(r)
	GroupsRouter(r)
	AgentsRouter(r)
	ProvidersRouter(r)
	SessionsRouter(r)
	ProjectsRouter(r)
	APIKeysRouter(r)
	UserConfigsRouter(r)
	SystemConfigsRouter(r)
	AgentDefaultsRouter(r)
	TasksRouter(r)
	MemoryRouter(r)
	SopsRouter(r)
	SkillsRouter(r)
	TodosRouter(r)
	ChatRouter(r)
	UsageRouter(r)
	DevicesRouter(r)
	// The internal routes live in their own package so that swag, which walks
	// this one, never pulls them into the public specification.
	internalapi.Router(r, config.InternalToken)
}

// LoadUser loads the user an access token names. It is the database hook the
// auth middleware calls on every authenticated request.
func LoadUser(ctx context.Context, id uuid.UUID) (*repository.User, error) {
	return repository.GetUserByID(ctx, config.DB, id)
}

// AuthenticateAPIKey resolves the user behind an API key. It is the hook the
// auth middleware calls when a request carries a key instead of an access
// token. A key that may not be used is reported as a rejected credential;
// anything else is a server-side failure. The key id is the only part of the
// key that reaches the request context.
func AuthenticateAPIKey(ctx context.Context, raw string) (*repository.User, uuid.UUID, error) {
	user, key, err := service.AuthenticateAPIKey(ctx, raw)
	if errors.Is(err, service.ErrInvalidAPIKey) {
		return nil, uuid.Nil, middlewares.ErrAPIKeyRejected
	}
	if err != nil {
		return nil, uuid.Nil, err
	}
	return user, key.ID, nil
}

// RecordLastSeen advances the user's last_seen_at. It is the hook the auth
// middleware calls once a request has authenticated as a person, so that the
// admin user listing can show how recently each account was in use.
func RecordLastSeen(ctx context.Context, id uuid.UUID) error {
	return repository.TouchLastSeen(ctx, config.DB, id)
}

// RecordDeviceSeen advances the device's last_seen_at. It is the hook the
// device middleware calls for a request that named a device and authenticated
// as a person.
func RecordDeviceSeen(ctx context.Context, userID, deviceID uuid.UUID) error {
	return repository.TouchDeviceLastSeen(ctx, config.DB, userID, deviceID)
}

// authRequired guards a route with bearer authentication.
func authRequired() gin.HandlerFunc {
	return middlewares.Auth([]byte(config.SecretKey), LoadUser, RecordLastSeen)
}

// authOrAPIKey guards a route with bearer authentication that accepts either an
// access token or an API key.
func authOrAPIKey() gin.HandlerFunc {
	return middlewares.AuthOrAPIKey([]byte(config.SecretKey), LoadUser, AuthenticateAPIKey, RecordLastSeen)
}

// superuserRequired guards a route with bearer authentication followed by the
// superuser check.
func superuserRequired() []gin.HandlerFunc {
	return []gin.HandlerFunc{authRequired(), middlewares.RequireSuperuser()}
}

// parseUUIDParam reads a UUID path parameter. It answers 400 and reports false
// when the value is not a UUID.
func parseUUIDParam(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		abortBadRequest(c, name+" must be a UUID.")
		return uuid.Nil, false
	}
	return id, true
}

// abortInternal logs err and answers 500.
func abortInternal(c *gin.Context, err error) {
	log.Printf("api: internal error: %v", err)
	utils.Abort(c, utils.Internal, "Internal server error.")
}

// abortBadRequest answers 400 for a body that cannot be decoded or a path
// parameter that is not a UUID.
func abortBadRequest(c *gin.Context, message string) {
	utils.Abort(c, utils.BadRequest, message)
}

// abortError maps the errors the service and repository layers return onto the
// error envelope. An unrecognised error is logged and reported as INTERNAL.
func abortError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrUsernameTaken):
		utils.Abort(c, utils.Conflict, "Username is already taken.")
	case errors.Is(err, service.ErrEmailTaken):
		utils.Abort(c, utils.Conflict, "Email is already taken.")
	case errors.Is(err, service.ErrGroupNameTaken):
		utils.Abort(c, utils.Conflict, "Group name is already taken.")
	case errors.Is(err, service.ErrAgentNameTaken):
		utils.Abort(c, utils.Conflict, "Agent name is already taken.")
	case errors.Is(err, service.ErrSopSlugTaken):
		utils.Abort(c, utils.Conflict, "That slug is already taken.")
	case errors.Is(err, repository.ErrSkillNotFound):
		utils.Abort(c, utils.NotFound, "Skill not found.")
	case errors.Is(err, service.ErrSkillArchiveMissing):
		utils.Abort(c, utils.NotFound, "The archive of this skill is missing.")
	case errors.Is(err, service.ErrProjectNameTaken):
		utils.Abort(c, utils.Conflict, "Project name is already taken.")
	case errors.Is(err, service.ErrProjectPathTaken):
		utils.Abort(c, utils.Conflict, "Project path is already taken.")
	case errors.Is(err, service.ErrTaskNameTaken):
		utils.Abort(c, utils.Conflict, "Task name is already taken.")
	case errors.Is(err, service.ErrTaskAgentAmbiguous):
		utils.Abort(c, utils.AgentAmbiguous, "More than one agent you can use carries that name.")
	case errors.Is(err, service.ErrTaskProviderAmbiguous):
		utils.Abort(c, utils.ProviderAmbiguous, "More than one provider you can use carries that name.")
	case errors.Is(err, service.ErrTaskDisabled):
		utils.Abort(c, utils.Conflict, "This task is paused. Enable it before running it.")
	case errors.Is(err, service.ErrTaskRunInFlight):
		utils.Abort(c, utils.Conflict, "This task is already running.")
	case errors.Is(err, service.ErrAgentPublicForbidden):
		utils.Abort(c, utils.Forbidden, "Only a superuser can share an agent.")
	case errors.Is(err, service.ErrSessionConflict):
		utils.Abort(c, utils.Conflict, "Session already exists.")
	case errors.Is(err, repository.ErrAgentNotFound):
		utils.Abort(c, utils.NotFound, "Agent not found.")
	case errors.Is(err, repository.ErrTaskNotFound):
		utils.Abort(c, utils.NotFound, "Task not found.")
	case errors.Is(err, repository.ErrSessionNotFound):
		utils.Abort(c, utils.NotFound, "Session not found.")
	case errors.Is(err, repository.ErrMemoryNotFound):
		utils.Abort(c, utils.NotFound, "Memory not found.")
	case errors.Is(err, repository.ErrStateNotFound):
		utils.Abort(c, utils.NotFound, "State not found.")
	case errors.Is(err, repository.ErrStateConflict):
		utils.Abort(c, utils.StateConflict, "The state was written by someone else; read it again.")
	case errors.Is(err, repository.ErrSopNotFound):
		utils.Abort(c, utils.NotFound, "Sop not found.")
	case errors.Is(err, repository.ErrPinnedLimit):
		utils.Abort(c, utils.PinnedLimit, "At most 5 rows of one agent may be pinned.")
	case errors.Is(err, repository.ErrUserNotFound):
		utils.Abort(c, utils.BadRequest, "User not found.")
	case errors.Is(err, repository.ErrGroupNotFound):
		utils.Abort(c, utils.BadRequest, "Group not found.")
	case errors.Is(err, repository.ErrProviderNotFound):
		utils.Abort(c, utils.NotFound, "Provider not found.")
	case errors.Is(err, service.ErrProviderPublicForbidden):
		utils.Abort(c, utils.Forbidden, "Only a superuser can share a provider.")
	case errors.Is(err, repository.ErrAPIKeyNotFound):
		utils.Abort(c, utils.NotFound, "API key not found.")
	case errors.Is(err, repository.ErrUserConfigNotFound):
		utils.Abort(c, utils.NotFound, "User config not found.")
	case errors.Is(err, repository.ErrSystemConfigNotFound):
		utils.Abort(c, utils.NotFound, "System config not found.")
	case errors.Is(err, repository.ErrAgentDefaultNotFound):
		utils.Abort(c, utils.NotFound, "Agent default not found.")
	case errors.Is(err, repository.ErrTodoNotFound):
		utils.Abort(c, utils.NotFound, "Todo not found.")
	case errors.Is(err, repository.ErrDeviceNotFound):
		utils.Abort(c, utils.NotFound, "Device not found.")
	case errors.Is(err, repository.ErrProjectNotFound):
		utils.Abort(c, utils.NotFound, "Project not found.")
	case errors.Is(err, service.ErrAPIKeyRevoked):
		utils.Abort(c, utils.Conflict, "This API key was deleted and cannot be brought back.")
	case errors.Is(err, service.ErrAPIKeyLapsed):
		utils.Abort(c, utils.Conflict, "This API key has expired. Set expires_at to a future time to renew it.")
	case errors.Is(err, service.ErrOldPassword):
		utils.Abort(c, utils.BadRequest, "Current password is incorrect.")
	case errors.Is(err, service.ErrLastSuperuser):
		utils.Abort(c, utils.LastSuperuser, "The last active superuser cannot be removed.")
	case errors.Is(err, service.ErrSelfDemote):
		utils.Abort(c, utils.Forbidden, "You cannot change your own superuser status.")
	case errors.Is(err, service.ErrSelfDeactivate):
		utils.Abort(c, utils.Conflict, "You cannot deactivate your own account.")

	default:
		var policy *service.PolicyError
		var validation *service.ValidationError
		var invalidContent *service.InvalidContentError
		var archive *service.SkillArchiveError
		switch {
		case errors.As(err, &archive):
			utils.Abort(c, utils.BadRequest, archive.Message)
		case errors.As(err, &policy):
			utils.Abort(c, utils.BadRequest, policy.Error())
		case errors.As(err, &validation):
			utils.Abort(c, utils.BadRequest, validation.Message)
		case errors.As(err, &invalidContent):
			utils.Abort(c, utils.InvalidContent, invalidContent.Message)
		default:
			abortInternal(c, err)
		}
	}
}

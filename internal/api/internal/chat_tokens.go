package internalapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"rqark-data-cloud/internal/config"
	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/service"
	"rqark-data-cloud/internal/utils"
)

// ChatTokenRequest is the body of POST /api/internal/chat/tokens. The session
// is named by the caller because the token it answers with is bound to the turn
// being answered.
type ChatTokenRequest struct {
	UserID    uuid.UUID `json:"user_id"`
	SessionID uuid.UUID `json:"session_id"`
}

// ChatTokenResponse is the answer to a chat token request. expires_in is the
// lifetime in seconds, so a caller can renew ahead of the expiry.
type ChatTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

// ChatToken signs the token a chat turn works with: bound to one session of one
// user, short-lived, and reaching only the routes a turn calls. The agent cloud
// asks for it instead of waiting for a browser to renew the user's own token,
// so a turn outlives the browser tab that started it.
func ChatToken(c *gin.Context) {
	var request ChatTokenRequest
	if err := c.ShouldBindJSON(&request); err != nil || request.UserID == uuid.Nil || request.SessionID == uuid.Nil {
		utils.Abort(c, utils.BadRequest, "user_id and session_id must be UUIDs.")
		return
	}

	user, err := repository.GetUserByID(c.Request.Context(), config.DB, request.UserID)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			utils.Abort(c, utils.NotFound, "No such user.")
			return
		}
		utils.Abort(c, utils.Internal, "Internal server error.")
		return
	}
	if !user.IsActive {
		utils.Abort(c, utils.Unauthorized, "This account is disabled.")
		return
	}

	if _, err := service.GetSession(c.Request.Context(), request.UserID, request.SessionID); err != nil {
		if errors.Is(err, repository.ErrSessionNotFound) {
			utils.Abort(c, utils.NotFound, "No such session.")
			return
		}
		utils.Abort(c, utils.Internal, "Internal server error.")
		return
	}

	token, err := utils.SignChatToken(request.UserID, request.SessionID, []byte(config.SecretKey), config.ChatTokenTTL)
	if err != nil {
		utils.Abort(c, utils.Internal, "Internal server error.")
		return
	}
	c.JSON(http.StatusOK, ChatTokenResponse{AccessToken: token, ExpiresIn: int(config.ChatTokenTTL.Seconds())})
}

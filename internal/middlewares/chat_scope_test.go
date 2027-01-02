package middlewares

import (
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/utils"
)

// newChatRouter serves the chat surface behind one middleware so a test only
// has to look at the status code.
func newChatRouter(mw gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)

	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r := gin.New()

	sessions := r.Group("/api/sessions", mw)
	sessions.GET("", ok)
	sessions.POST("", ok)
	sessions.GET("/:uuid", ok)
	sessions.PUT("/:uuid", ok)
	sessions.DELETE("/:uuid", ok)
	sessions.GET("/:uuid/messages", ok)

	r.GET("/api/agents", mw, ok)
	r.GET("/api/providers", mw, ok)
	r.GET("/api/sops", mw, ok)
	r.GET("/api/user-config", mw, ok)
	r.GET("/api/projects/:uuid", mw, ok)
	r.DELETE("/api/agents/:uuid", mw, ok)

	memory := r.Group("/api/memory", mw)
	memory.GET("/state", ok)
	memory.PUT("/state", ok)
	memory.POST("", ok)
	memory.POST("/search", ok)
	memory.POST("/prompt", ok)
	memory.DELETE("/state", ok)

	chat := r.Group("/api/chat", mw)
	chat.POST("/:uuid/chat/completions", ok)

	return r
}

// chatToken mints a chat token for the given session under testSecret.
func chatToken(t *testing.T, user *repository.User, sessionID uuid.UUID) string {
	t.Helper()

	raw, err := utils.SignChatToken(user.ID, sessionID, testSecret, time.Minute)
	if err != nil {
		t.Fatalf("SignChatToken: %v", err)
	}
	return raw
}

// TestChatTokenReachesTheTurnRoutes covers what one turn calls: the agent, the
// provider, the SOPs, its own session, the memory it reads and writes, and the
// model proxy.
func TestChatTokenReachesTheTurnRoutes(t *testing.T) {
	user := testUser()
	sessionID := uuid.New()
	r := newChatRouter(Auth(testSecret, activeLoader(user), nopLastSeen))
	raw := chatToken(t, user, sessionID)

	allowed := []struct{ method, path string }{
		{http.MethodGet, "/api/agents"},
		{http.MethodGet, "/api/providers"},
		{http.MethodGet, "/api/sops"},
		{http.MethodGet, "/api/user-config"},
		{http.MethodGet, "/api/sessions/" + sessionID.String()},
		{http.MethodPut, "/api/sessions/" + sessionID.String()},
		{http.MethodGet, "/api/sessions/" + sessionID.String() + "/messages"},
		{http.MethodGet, "/api/projects/" + uuid.New().String()},
		{http.MethodPost, "/api/memory"},
		{http.MethodPut, "/api/memory/state"},
		{http.MethodGet, "/api/memory/state"},
		{http.MethodPost, "/api/memory/search"},
		{http.MethodPost, "/api/memory/prompt"},
		{http.MethodPost, "/api/chat/" + uuid.New().String() + "/chat/completions"},
	}
	for _, route := range allowed {
		recorder := call(r, route.method, route.path, raw)
		if recorder.Code != http.StatusOK {
			t.Errorf("%s %s = %d, want %d (body %q)", route.method, route.path, recorder.Code, http.StatusOK, recorder.Body.String())
		}
	}
}

// TestChatTokenIsHeldToItsOwnSessionAndWhitelist covers the rest: another
// session's uuid, a delete, and a route outside the whitelist.
func TestChatTokenIsHeldToItsOwnSessionAndWhitelist(t *testing.T) {
	user := testUser()
	sessionID := uuid.New()
	otherID := uuid.New()
	r := newChatRouter(Auth(testSecret, activeLoader(user), nopLastSeen))
	raw := chatToken(t, user, sessionID)

	refused := []struct{ method, path string }{
		{http.MethodGet, "/api/sessions/" + otherID.String()},
		{http.MethodPut, "/api/sessions/" + otherID.String()},
		{http.MethodGet, "/api/sessions/" + otherID.String() + "/messages"},
		{http.MethodDelete, "/api/sessions/" + sessionID.String()},
		{http.MethodGet, "/api/sessions"},
		{http.MethodDelete, "/api/agents/" + uuid.New().String()},
		{http.MethodDelete, "/api/memory/state"},
	}
	for _, route := range refused {
		recorder := call(r, route.method, route.path, raw)
		if recorder.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want %d (body %q)", route.method, route.path, recorder.Code, http.StatusForbidden, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != utils.Forbidden {
			t.Errorf("%s %s code = %q, want %q", route.method, route.path, code, utils.Forbidden)
		}
	}
}

// TestChatTokenOfADisabledUserIsRefused covers the account check running before
// the scope check.
func TestChatTokenOfADisabledUserIsRefused(t *testing.T) {
	user := testUser()
	user.IsActive = false
	sessionID := uuid.New()
	r := newChatRouter(Auth(testSecret, activeLoader(user), nopLastSeen))

	recorder := call(r, http.MethodGet, "/api/sessions/"+sessionID.String(), chatToken(t, user, sessionID))

	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

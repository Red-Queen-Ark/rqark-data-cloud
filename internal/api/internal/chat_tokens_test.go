package internalapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"rqark-data-cloud/internal/middlewares"
	"rqark-data-cloud/internal/utils"
)

// postChatToken sends one chat token request with the given headers and body.
func postChatToken(r *gin.Engine, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/internal/chat/tokens", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		request.Header.Set(key, value)
	}

	recorder := httptest.NewRecorder()
	r.ServeHTTP(recorder, request)
	return recorder
}

// TestChatTokenRequiresTheInternalToken covers the guard: the shared secret is
// the only credential this endpoint accepts, and no secret means no caller.
func TestChatTokenRequiresTheInternalToken(t *testing.T) {
	r := newTestRouter(testInternalToken)

	recorder := postChatToken(r, `{"user_id":"`+uuid.NewString()+`","session_id":"`+uuid.NewString()+`"}`, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d (body %q)", recorder.Code, http.StatusUnauthorized, recorder.Body.String())
	}
	var body utils.ErrorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != utils.Unauthorized {
		t.Errorf("code = %q, want %q", body.Error.Code, utils.Unauthorized)
	}
}

// TestChatTokenRefusesAMalformedBody covers the body check: a missing id or a
// value that is not a UUID is a bad request rather than a lookup.
func TestChatTokenRefusesAMalformedBody(t *testing.T) {
	r := newTestRouter(testInternalToken)
	headers := map[string]string{middlewares.InternalTokenHeader: testInternalToken}

	for _, body := range []string{`{}`, `{"user_id":"nope","session_id":"` + uuid.NewString() + `"}`, `{"user_id":"` + uuid.NewString() + `"}`, `not json`} {
		recorder := postChatToken(r, body, headers)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d, want %d (body %q)", body, recorder.Code, http.StatusBadRequest, recorder.Body.String())
		}
	}
}

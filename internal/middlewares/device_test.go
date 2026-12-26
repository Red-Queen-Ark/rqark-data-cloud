package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"rqark-data-cloud/internal/repository"
)

func deviceRequest(r *gin.Engine, token, deviceHeader string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	if deviceHeader != "" {
		request.Header.Set(DeviceHeader, deviceHeader)
	}
	recorder := httptest.NewRecorder()
	r.ServeHTTP(recorder, request)
	return recorder
}

func deviceRouter(user *repository.User, record DeviceRecorder, handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/protected", Auth(testSecret, activeLoader(user), nopLastSeen), Device(record), handler)
	return r
}

func TestDeviceMiddlewareRecordsTheNamedDevice(t *testing.T) {
	user := testUser()
	deviceID := uuid.New()
	var gotUser, gotDevice uuid.UUID
	calls := 0
	record := func(_ context.Context, userID, id uuid.UUID) error {
		calls++
		gotUser, gotDevice = userID, id
		return nil
	}
	r := deviceRouter(user, record, func(c *gin.Context) { c.Status(http.StatusOK) })

	if recorder := deviceRequest(r, token(t, user, time.Minute), deviceID.String()); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}

	if calls != 1 || gotUser != user.ID || gotDevice != deviceID {
		t.Errorf("recorded (%d, %s, %s), want (1, %s, %s)", calls, gotUser, gotDevice, user.ID, deviceID)
	}
}

func TestDeviceMiddlewareIgnoresMissingOrInvalidHeader(t *testing.T) {
	user := testUser()
	calls := 0
	record := func(context.Context, uuid.UUID, uuid.UUID) error {
		calls++
		return nil
	}
	r := deviceRouter(user, record, func(c *gin.Context) {
		if _, ok := CurrentDevice(c); ok {
			t.Errorf("CurrentDevice reported a device for an unset or invalid header")
		}
		c.Status(http.StatusOK)
	})
	raw := token(t, user, time.Minute)

	if recorder := deviceRequest(r, raw, ""); recorder.Code != http.StatusOK {
		t.Fatalf("missing header: status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder := deviceRequest(r, raw, "not-a-uuid"); recorder.Code != http.StatusOK {
		t.Fatalf("invalid header: status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if calls != 0 {
		t.Errorf("recorded %d times, want 0", calls)
	}
}

func TestIsAgentCloudRequiresTheUsersOwnID(t *testing.T) {
	user := testUser()
	var seen bool
	r := deviceRouter(user, nil, func(c *gin.Context) {
		seen = IsAgentCloud(c)
		c.Status(http.StatusOK)
	})
	raw := token(t, user, time.Minute)

	deviceRequest(r, raw, user.ID.String())
	if !seen {
		t.Error("a request naming the user id as its device was not reported as the agent cloud")
	}

	deviceRequest(r, raw, uuid.New().String())
	if seen {
		t.Error("a request naming another device was reported as the agent cloud")
	}

	deviceRequest(r, raw, "")
	if seen {
		t.Error("a request with no device header was reported as the agent cloud")
	}
}

func TestDeviceMiddlewareDropsRecordErrors(t *testing.T) {
	user := testUser()
	record := func(context.Context, uuid.UUID, uuid.UUID) error {
		return context.Canceled
	}
	r := deviceRouter(user, record, func(c *gin.Context) { c.Status(http.StatusOK) })

	if recorder := deviceRequest(r, token(t, user, time.Minute), uuid.New().String()); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

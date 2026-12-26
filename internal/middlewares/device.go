package middlewares

import (
	"context"
	"log"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// DeviceHeader is the request header a client uses to name the device it is
// calling from.
const DeviceHeader = "X-Rqark-Device"

const deviceContextKey = "middlewares.deviceID"

// DeviceRecorder records that a device was active at this moment.
type DeviceRecorder func(ctx context.Context, userID, deviceID uuid.UUID) error

// Device reads the optional X-Rqark-Device header. A missing header or one that
// is not a UUID means the request named no device: it is passed through
// untouched and authentication is not affected. A named device is recorded for
// the authenticated user once the request has been handled; a failure to write
// that presence is logged and dropped.
func Device(record DeviceRecorder) gin.HandlerFunc {
	return func(c *gin.Context) {
		deviceID, ok := deviceIDFromHeader(c.GetHeader(DeviceHeader))
		if !ok {
			c.Next()
			return
		}
		c.Set(deviceContextKey, deviceID)
		c.Next()

		if record == nil {
			return
		}
		user, found := CurrentUser(c)
		if !found {
			return
		}
		if err := record(c.Request.Context(), user.ID, deviceID); err != nil {
			log.Printf("middlewares: record device seen for user %s device %s: %v", user.ID, deviceID, err)
		}
	}
}

// CurrentDevice returns the device named by the request header. The second
// result is false when the request named no device, or named one that is not a
// UUID.
func CurrentDevice(c *gin.Context) (uuid.UUID, bool) {
	value, ok := c.Get(deviceContextKey)
	if !ok {
		return uuid.Nil, false
	}
	id, ok := value.(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

// IsAgentCloud reports whether the request came from the agent cloud. The
// agent cloud sends its user's id as the device id, and no other client can
// register or hold that id: POST /api/devices refuses it.
func IsAgentCloud(c *gin.Context) bool {
	deviceID, ok := CurrentDevice(c)
	if !ok {
		return false
	}
	user, ok := CurrentUser(c)
	if !ok {
		return false
	}
	return deviceID == user.ID
}

func deviceIDFromHeader(header string) (uuid.UUID, bool) {
	if header == "" {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(header)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"rqark-data-cloud/internal/middlewares"
	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/service"
	"rqark-data-cloud/internal/utils"
)

// DeviceDTO is one registered device of the caller. device_id is the uuid the
// client generated and keeps in its own cloud.yml; id is the row id.
type DeviceDTO struct {
	ID         uuid.UUID  `json:"id" example:"7a1b1c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d"`
	DeviceID   uuid.UUID  `json:"device_id" example:"9f8e7d6c-5b4a-4321-8fed-cba987654321"`
	Name       string     `json:"name" example:"MacBook-Pro.local"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// CreateDeviceRequest is the body of POST /api/devices. device_id is the uuid
// the client already generated; when it is absent the cloud mints one. A repeat
// of the same (user, device_id) is not an error: the stored device is returned
// unchanged with 200.
type CreateDeviceRequest struct {
	DeviceID *uuid.UUID `json:"device_id"`
	Name     string     `json:"name" example:"MacBook-Pro.local"`
}

// UpdateDeviceRequest is the body of PATCH /api/devices/{uuid}. Only the display
// name may change.
type UpdateDeviceRequest struct {
	Name string `json:"name" example:"MacBook-Pro.local"`
}

func toDeviceDTO(device *repository.Device) DeviceDTO {
	return DeviceDTO{
		ID:         device.ID,
		DeviceID:   device.DeviceID,
		Name:       device.Name,
		LastSeenAt: device.LastSeenAt,
		CreatedAt:  device.CreatedAt,
		UpdatedAt:  device.UpdatedAt,
	}
}

// ListDevices returns the caller's devices.
//
//	@Summary		List devices
//	@Description	Returns every device of the caller, ordered by creation time. Not paginated: it is one account's own device list.
//	@Tags			devices
//	@Security		BearerAuth
//	@Produce		json
//	@Success		200	{array}		DeviceDTO
//	@Failure		401	{object}	utils.ErrorResponse
//	@Failure		500	{object}	utils.ErrorResponse
//	@Router			/devices [get]
func ListDevices(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}

	devices, err := service.ListDevices(c.Request.Context(), actor.ID)
	if err != nil {
		abortInternal(c, err)
		return
	}

	items := make([]DeviceDTO, 0, len(devices))
	for i := range devices {
		items = append(items, toDeviceDTO(&devices[i]))
	}
	c.JSON(http.StatusOK, items)
}

// CreateDevice registers a device.
//
//	@Summary		Register a device
//	@Description	Registers the caller's device under the uuid it carries. A repeat of the same device_id for the same user answers 200 with the stored device instead of an error. A new device answers 201 with a Location header.
//	@Tags			devices
//	@Security		BearerAuth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		CreateDeviceRequest	true	"Device to register"
//	@Success		201		{object}	DeviceDTO
//	@Success		200		{object}	DeviceDTO
//	@Header			201		{string}	Location	"URL of the device"
//	@Failure		400		{object}	utils.ErrorResponse
//	@Failure		401		{object}	utils.ErrorResponse
//	@Failure		500		{object}	utils.ErrorResponse
//	@Router			/devices [post]
func CreateDevice(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}

	var request CreateDeviceRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		abortBadRequest(c, "Malformed request body.")
		return
	}

	device, created, err := service.CreateDevice(c.Request.Context(), actor.ID, service.CreateDeviceInput{
		DeviceID: request.DeviceID,
		Name:     request.Name,
	})
	if err != nil {
		abortError(c, err)
		return
	}

	c.Header("Location", "/api/devices/"+device.DeviceID.String())
	if created {
		c.JSON(http.StatusCreated, toDeviceDTO(device))
		return
	}
	c.JSON(http.StatusOK, toDeviceDTO(device))
}

// GetDevice returns one device.
//
//	@Summary		Get a device
//	@Description	Returns one of the caller's devices, addressed by its device_id. Another user's device is reported as 404.
//	@Tags			devices
//	@Security		BearerAuth
//	@Produce		json
//	@Param			uuid	path		string	true	"Device ID"	format(uuid)
//	@Success		200		{object}	DeviceDTO
//	@Failure		400		{object}	utils.ErrorResponse
//	@Failure		401		{object}	utils.ErrorResponse
//	@Failure		404		{object}	utils.ErrorResponse
//	@Failure		500		{object}	utils.ErrorResponse
//	@Router			/devices/{uuid} [get]
func GetDevice(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}
	deviceID, ok := parseUUIDParam(c, "uuid")
	if !ok {
		return
	}

	device, err := service.GetDevice(c.Request.Context(), actor.ID, deviceID)
	if err != nil {
		abortError(c, err)
		return
	}
	c.JSON(http.StatusOK, toDeviceDTO(device))
}

// UpdateDevice renames one device.
//
//	@Summary		Rename a device
//	@Description	Sets the display name of one of the caller's devices, addressed by its device_id. Another user's device is reported as 404.
//	@Tags			devices
//	@Security		BearerAuth
//	@Accept			json
//	@Produce		json
//	@Param			uuid	path		string				true	"Device ID"	format(uuid)
//	@Param			request	body		UpdateDeviceRequest	true	"New name"
//	@Success		200		{object}	DeviceDTO
//	@Failure		400		{object}	utils.ErrorResponse
//	@Failure		401		{object}	utils.ErrorResponse
//	@Failure		404		{object}	utils.ErrorResponse
//	@Failure		500		{object}	utils.ErrorResponse
//	@Router			/devices/{uuid} [patch]
func UpdateDevice(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}
	deviceID, ok := parseUUIDParam(c, "uuid")
	if !ok {
		return
	}

	var request UpdateDeviceRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		abortBadRequest(c, "Malformed request body.")
		return
	}

	device, err := service.UpdateDeviceName(c.Request.Context(), actor.ID, deviceID, request.Name)
	if err != nil {
		abortError(c, err)
		return
	}
	c.JSON(http.StatusOK, toDeviceDTO(device))
}

// DeleteDevice removes one device.
//
//	@Summary		Delete a device
//	@Description	Hard delete of one of the caller's devices, addressed by its device_id. Another user's device is reported as 404.
//	@Tags			devices
//	@Security		BearerAuth
//	@Param			uuid	path	string	true	"Device ID"	format(uuid)
//	@Success		204
//	@Failure		400	{object}	utils.ErrorResponse
//	@Failure		401	{object}	utils.ErrorResponse
//	@Failure		404	{object}	utils.ErrorResponse
//	@Failure		500	{object}	utils.ErrorResponse
//	@Router			/devices/{uuid} [delete]
func DeleteDevice(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}
	deviceID, ok := parseUUIDParam(c, "uuid")
	if !ok {
		return
	}

	if err := service.DeleteDevice(c.Request.Context(), actor.ID, deviceID); err != nil {
		abortError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// DevicesRouter registers the device routes. Every row belongs to the caller,
// and every lookup is scoped to the user behind the access token or the API
// key.
func DevicesRouter(r *gin.Engine) {
	devices := r.Group("/api/devices", authOrAPIKey())
	devices.GET("", ListDevices)
	devices.POST("", CreateDevice)
	devices.GET("/:uuid", GetDevice)
	devices.PATCH("/:uuid", UpdateDevice)
	devices.DELETE("/:uuid", DeleteDevice)
}

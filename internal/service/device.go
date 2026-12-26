package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"rqark-data-cloud/internal/config"
	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/utils"
)

const maxDeviceNameLen = 255

type CreateDeviceInput struct {
	DeviceID *uuid.UUID
	Name     string
}

func normalizeDeviceName(name string) (string, error) {
	trimmed := strings.TrimSpace(utils.StripNullChars(name).(string))
	if len(trimmed) > maxDeviceNameLen {
		return "", &ValidationError{Message: "name is too long."}
	}
	return trimmed, nil
}

func ListDevices(ctx context.Context, userID uuid.UUID) ([]repository.Device, error) {
	return repository.ListDevices(ctx, config.DB, userID)
}

func GetDevice(ctx context.Context, userID, deviceID uuid.UUID) (*repository.Device, error) {
	return repository.GetDeviceByDeviceID(ctx, config.DB, userID, deviceID)
}

func CreateDevice(ctx context.Context, userID uuid.UUID, in CreateDeviceInput) (*repository.Device, bool, error) {
	name, err := normalizeDeviceName(in.Name)
	if err != nil {
		return nil, false, err
	}

	deviceID := uuid.New()
	if in.DeviceID != nil {
		deviceID = *in.DeviceID
	}
	if deviceID == userID {
		return nil, false, &ValidationError{Message: "device_id is reserved for the agent cloud."}
	}

	existing, err := repository.GetDeviceByDeviceID(ctx, config.DB, userID, deviceID)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, repository.ErrDeviceNotFound) {
		return nil, false, err
	}

	now := time.Now().UTC()
	device := &repository.Device{
		ID:         uuid.New(),
		UserID:     userID,
		DeviceID:   deviceID,
		Name:       name,
		LastSeenAt: &now,
	}
	if err := repository.CreateDevice(ctx, config.DB, device); err != nil {
		mapped := mapWriteError(err)
		if errors.Is(mapped, ErrDeviceTaken) {
			existing, lookupErr := repository.GetDeviceByDeviceID(ctx, config.DB, userID, deviceID)
			if lookupErr == nil {
				return existing, false, nil
			}
		}
		return nil, false, mapped
	}
	return device, true, nil
}

func UpdateDeviceName(ctx context.Context, userID, deviceID uuid.UUID, name string) (*repository.Device, error) {
	device, err := repository.GetDeviceByDeviceID(ctx, config.DB, userID, deviceID)
	if err != nil {
		return nil, err
	}
	normalized, err := normalizeDeviceName(name)
	if err != nil {
		return nil, err
	}
	device.Name = normalized
	if err := repository.SaveDevice(ctx, config.DB, device); err != nil {
		return nil, err
	}
	return device, nil
}

func DeleteDevice(ctx context.Context, userID, deviceID uuid.UUID) error {
	return repository.DeleteDevice(ctx, config.DB, userID, deviceID)
}

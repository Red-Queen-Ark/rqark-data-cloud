package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"rqark-data-cloud/internal/repository"
)

func testDeviceDatabase(t *testing.T) *gorm.DB {
	t.Helper()

	db := testDatabase(t)
	if err := db.AutoMigrate(&repository.Device{}); err != nil {
		t.Fatalf("automigrate devices: %v", err)
	}
	return db
}

func testDeviceOwner(t *testing.T, db *gorm.DB) *repository.User {
	t.Helper()

	id := uuid.New()
	user := &repository.User{
		ID:             id,
		Username:       "devicetest-" + id.String(),
		Email:          id.String() + "@example.com",
		HashedPassword: "not-a-hash",
		IsActive:       true,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	t.Cleanup(func() {
		db.Where("user_id = ?", id).Delete(&repository.Device{})
		db.Delete(&repository.User{}, "id = ?", id)
	})
	return user
}

func TestCreateDeviceStoresTheClientDeviceID(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)
	deviceID := uuid.New()

	device, created, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID, Name: "  MacBook-Pro.local "})
	if err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}

	if !created {
		t.Error("created = false on a fresh device")
	}
	if device.DeviceID != deviceID {
		t.Errorf("device_id = %s, want %s", device.DeviceID, deviceID)
	}
	if device.Name != "MacBook-Pro.local" {
		t.Errorf("name = %q, want %q", device.Name, "MacBook-Pro.local")
	}
	if device.LastSeenAt == nil {
		t.Error("last_seen_at is nil on a new device")
	}
}

func TestCreateDeviceIsIdempotentForTheSameUser(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)
	deviceID := uuid.New()

	first, _, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID, Name: "first"})
	if err != nil {
		t.Fatalf("first CreateDevice: %v", err)
	}
	second, created, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID, Name: "second"})
	if err != nil {
		t.Fatalf("second CreateDevice: %v", err)
	}

	if created {
		t.Error("created = true on a repeat device_id")
	}
	if second.ID != first.ID || second.Name != "first" {
		t.Errorf("repeat returned %+v, want the stored row %+v", second, first)
	}
}

func TestCreateDeviceRefusesTheUserIdAsADeviceID(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)

	_, _, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &owner.ID, Name: "agent cloud"})
	var validation *ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("err = %v, want a ValidationError", err)
	}

	devices, err := ListDevices(context.Background(), owner.ID)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if len(devices) != 0 {
		t.Errorf("stored %d devices for a reserved device_id, want 0", len(devices))
	}
}

func TestCreateDeviceRejectsALongName(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)
	deviceID := uuid.New()

	_, _, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID, Name: strings.Repeat("a", maxDeviceNameLen+1)})
	var validation *ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("err = %v, want a ValidationError", err)
	}
}

func TestDeleteDeviceOnlyRemovesTheCallersDevice(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)
	other := testDeviceOwner(t, db)
	deviceID := uuid.New()

	if _, _, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID}); err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	if err := DeleteDevice(context.Background(), other.ID, deviceID); !errors.Is(err, repository.ErrDeviceNotFound) {
		t.Errorf("cross-user delete err = %v, want ErrDeviceNotFound", err)
	}
	if err := DeleteDevice(context.Background(), owner.ID, deviceID); err != nil {
		t.Errorf("owner delete err = %v", err)
	}
}

func TestUpdateDeviceNameKeepsTheDeviceID(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)
	deviceID := uuid.New()

	if _, _, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID, Name: "old"}); err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	updated, err := UpdateDeviceName(context.Background(), owner.ID, deviceID, "new")
	if err != nil {
		t.Fatalf("UpdateDeviceName: %v", err)
	}
	if updated.DeviceID != deviceID || updated.Name != "new" {
		t.Errorf("device = %+v, want device_id %s name new", updated, deviceID)
	}
}

func TestTouchDeviceLastSeenAdvancesTheTimestamp(t *testing.T) {
	db := testDeviceDatabase(t)
	owner := testDeviceOwner(t, db)
	deviceID := uuid.New()

	device, _, err := CreateDevice(context.Background(), owner.ID, CreateDeviceInput{DeviceID: &deviceID})
	if err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	before := *device.LastSeenAt
	if err := repository.TouchDeviceLastSeen(context.Background(), db, owner.ID, deviceID); err != nil {
		t.Fatalf("TouchDeviceLastSeen: %v", err)
	}

	stored, err := repository.GetDeviceByDeviceID(context.Background(), db, owner.ID, deviceID)
	if err != nil {
		t.Fatalf("GetDeviceByDeviceID: %v", err)
	}
	if stored.LastSeenAt == nil || stored.LastSeenAt.Before(before) {
		t.Errorf("last_seen_at = %v, want it not before %v", stored.LastSeenAt, before)
	}
}

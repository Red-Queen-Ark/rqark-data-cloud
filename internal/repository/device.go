package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrDeviceNotFound = errors.New("repository: device not found")

type Device struct {
	ID         uuid.UUID  `gorm:"type:uuid;primaryKey"`
	UserID     uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_devices_user_id_device_id,priority:1"`
	DeviceID   uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_devices_user_id_device_id,priority:2"`
	Name       string     `gorm:"type:varchar(255);not null;default:''"`
	LastSeenAt *time.Time `gorm:"type:timestamptz"`
	CreatedAt  time.Time  `gorm:"not null"`
	UpdatedAt  time.Time  `gorm:"not null"`

	User User `gorm:"foreignKey:UserID;references:ID"`
}

func (Device) TableName() string { return "devices" }

const deviceLastSeenResolution = 5 * time.Minute

func GetDeviceByDeviceID(ctx context.Context, db *gorm.DB, userID, deviceID uuid.UUID) (*Device, error) {
	var device Device
	if err := db.WithContext(ctx).First(&device, "user_id = ? AND device_id = ?", userID, deviceID).Error; err != nil {
		return nil, deviceLookupError(err)
	}
	return &device, nil
}

func CreateDevice(ctx context.Context, db *gorm.DB, device *Device) error {
	return db.WithContext(ctx).Create(device).Error
}

func SaveDevice(ctx context.Context, db *gorm.DB, device *Device) error {
	return db.WithContext(ctx).Save(device).Error
}

func ListDevices(ctx context.Context, db *gorm.DB, userID uuid.UUID) ([]Device, error) {
	devices := []Device{}
	err := db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at").Order("id").
		Find(&devices).Error
	if err != nil {
		return nil, err
	}
	return devices, nil
}

func DeleteDevice(ctx context.Context, db *gorm.DB, userID, deviceID uuid.UUID) error {
	result := db.WithContext(ctx).
		Where("user_id = ?", userID).
		Delete(&Device{}, "device_id = ?", deviceID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

func TouchDeviceLastSeen(ctx context.Context, db *gorm.DB, userID, deviceID uuid.UUID) error {
	now := time.Now().UTC()
	return db.WithContext(ctx).
		Model(&Device{}).
		Where(
			"user_id = ? AND device_id = ? AND (last_seen_at IS NULL OR last_seen_at < ?)",
			userID, deviceID, now.Add(-deviceLastSeenResolution),
		).
		UpdateColumn("last_seen_at", now).Error
}

func deviceLookupError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrDeviceNotFound
	}
	return err
}

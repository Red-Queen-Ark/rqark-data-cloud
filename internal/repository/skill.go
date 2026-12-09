package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ErrSkillNotFound is returned when no skill row matches the lookup.
var ErrSkillNotFound = errors.New("repository: skill not found")

// Skill is the skills table: one uploaded skill archive in the marketplace.
//
// A skill is global rather than per-user: the marketplace is one catalogue every
// user installs from, and only a superuser can add to it. The archive itself is
// never unpacked here; the row carries the metadata read out of its SKILL.md at
// upload time, so the list answers without touching the file.
type Skill struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey"`
	// Name is the skill name from the SKILL.md frontmatter, and the name a
	// client installs by. It is also the archive's file name under SKILLS_PATH,
	// so the same whitelist as a sop slug is repeated as a CHECK constraint.
	Name string `gorm:"type:varchar(64);not null;uniqueIndex:idx_skills_name;check:chk_skills_name,name ~ '^[a-z0-9][a-z0-9-]{0,63}$'"`
	// Description is the one line the marketplace and the prompt show.
	Description string `gorm:"type:varchar(1024);not null;default:''"`
	// Version is whatever the frontmatter said, free-form: nothing depends on it
	// being comparable.
	Version string `gorm:"type:varchar(64);not null;default:''"`
	// SizeBytes is the size of the stored archive, so a client can show it
	// without asking for the file.
	SizeBytes int64 `gorm:"not null;default:0"`
	// UploadedBy records who added the row. It is informational: the row does not
	// belong to that user and survives their deletion.
	UploadedBy uuid.UUID `gorm:"type:uuid;not null"`
	CreatedAt  time.Time `gorm:"not null"`
	UpdatedAt  time.Time `gorm:"not null"`
}

// TableName pins the table name to the plural the design uses.
func (Skill) TableName() string { return "skills" }

// ListSkills returns every skill, name ascending. The catalogue is small and
// unpaged on purpose: the marketplace shows all of it in one view.
func ListSkills(ctx context.Context, db *gorm.DB) ([]Skill, error) {
	skills := []Skill{}
	if err := db.WithContext(ctx).Order("name ASC").Find(&skills).Error; err != nil {
		return nil, err
	}
	return skills, nil
}

// GetSkill loads one row by name.
func GetSkill(ctx context.Context, db *gorm.DB, name string) (*Skill, error) {
	var skill Skill
	if err := db.WithContext(ctx).First(&skill, "name = ?", name).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSkillNotFound
		}
		return nil, err
	}
	return &skill, nil
}

// UpsertSkill stores a row, replacing the metadata of a name that already
// exists. An upload of a name that is taken replaces the archive rather than
// failing, so a new version of a skill needs no delete in between.
func UpsertSkill(ctx context.Context, db *gorm.DB, skill *Skill) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing Skill
		err := tx.First(&existing, "name = ?", skill.Name).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Create(skill).Error
		}
		if err != nil {
			return err
		}
		skill.ID = existing.ID
		skill.CreatedAt = existing.CreatedAt
		return tx.Model(&Skill{}).Where("id = ?", existing.ID).Updates(map[string]any{
			"description": skill.Description,
			"version":     skill.Version,
			"size_bytes":  skill.SizeBytes,
			"uploaded_by": skill.UploadedBy,
			"updated_at":  time.Now().UTC(),
		}).Error
	})
}

// DeleteSkill removes one row by name. A row that does not exist is reported as
// ErrSkillNotFound.
func DeleteSkill(ctx context.Context, db *gorm.DB, name string) error {
	result := db.WithContext(ctx).Where("name = ?", name).Delete(&Skill{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrSkillNotFound
	}
	return nil
}

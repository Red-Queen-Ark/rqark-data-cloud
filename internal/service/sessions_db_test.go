package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"rqark-data-cloud/internal/repository"
)

func testSessionDatabase(t *testing.T) *gorm.DB {
	t.Helper()

	db := testDatabase(t)
	if err := db.AutoMigrate(&repository.Provider{}, &repository.Session{}); err != nil {
		t.Fatalf("automigrate sessions: %v", err)
	}
	return db
}

func testSessionOwner(t *testing.T, db *gorm.DB) *repository.User {
	t.Helper()

	id := uuid.New()
	user := &repository.User{
		ID:             id,
		Username:       "sessiontest-" + id.String(),
		Email:          id.String() + "@example.com",
		HashedPassword: "not-a-hash",
		IsActive:       true,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		db.Where("user_id = ?", id).Delete(&repository.Session{})
		db.Where("user_id = ?", id).Delete(&repository.Provider{})
		db.Delete(&repository.User{}, "id = ?", id)
	})
	return user
}

func testSessionProvider(t *testing.T, db *gorm.DB, userID uuid.UUID, name, modelName string) *repository.Provider {
	t.Helper()

	provider := &repository.Provider{
		ID:        uuid.New(),
		UserID:    userID,
		Name:      name,
		ModelName: modelName,
		APIKey:    "key",
		APIBase:   "https://example.com",
	}
	if err := db.Create(provider).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	return provider
}

func TestCreateSessionStoresTheResolvedProviderName(t *testing.T) {
	db := testSessionDatabase(t)
	owner := testSessionOwner(t, db)
	testSessionProvider(t, db, owner.ID, "openai", "gpt-4o")

	session, err := CreateSession(context.Background(), owner.ID, CreateSessionInput{ProviderName: "openai"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if session.ProviderName != "openai" {
		t.Fatalf("provider_name = %q, want openai", session.ProviderName)
	}
}

func TestCreateSessionFallsBackToTheModelName(t *testing.T) {
	db := testSessionDatabase(t)
	owner := testSessionOwner(t, db)
	testSessionProvider(t, db, owner.ID, "", "gpt-4o-mini")

	session, err := CreateSession(context.Background(), owner.ID, CreateSessionInput{ProviderName: "gpt-4o-mini"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if session.ProviderName != "gpt-4o-mini" {
		t.Fatalf("provider_name = %q, want gpt-4o-mini", session.ProviderName)
	}
}

func TestCreateSessionRejectsAnUnknownProvider(t *testing.T) {
	db := testSessionDatabase(t)
	owner := testSessionOwner(t, db)

	if _, err := CreateSession(context.Background(), owner.ID, CreateSessionInput{ProviderName: "nope"}); err == nil {
		t.Fatal("create session with an unknown provider succeeded")
	}
}

func TestUpdateSessionChangesTheProviderName(t *testing.T) {
	db := testSessionDatabase(t)
	owner := testSessionOwner(t, db)
	testSessionProvider(t, db, owner.ID, "openai", "gpt-4o")
	testSessionProvider(t, db, owner.ID, "anthropic", "claude")

	session, err := CreateSession(context.Background(), owner.ID, CreateSessionInput{ProviderName: "openai"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	providerName := "anthropic"
	updated, err := UpdateSession(context.Background(), owner.ID, session.ID, UpdateSessionInput{ProviderName: &providerName})
	if err != nil {
		t.Fatalf("update session: %v", err)
	}
	if updated.ProviderName != "anthropic" {
		t.Fatalf("provider_name = %q, want anthropic", updated.ProviderName)
	}
}

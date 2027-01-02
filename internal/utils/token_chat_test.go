package utils

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestChatTokenNamesItsSession covers what a chat token has to carry: the user
// it acts for and the one session the turn is answering, and no task.
func TestChatTokenNamesItsSession(t *testing.T) {
	userID, sessionID := uuid.New(), uuid.New()

	raw, err := SignChatToken(userID, sessionID, tokenTestSecret, time.Minute)
	if err != nil {
		t.Fatalf("SignChatToken: %v", err)
	}

	claims, err := ParseTokenClaims(raw, tokenTestSecret)
	if err != nil {
		t.Fatalf("ParseTokenClaims: %v", err)
	}
	if claims.Scope != ScopeChat {
		t.Errorf("scope = %q, want %q", claims.Scope, ScopeChat)
	}
	if claims.UserID != userID || claims.SessionID != sessionID {
		t.Errorf("claims = %s/%s, want %s/%s", claims.UserID, claims.SessionID, userID, sessionID)
	}
	if claims.TaskID != uuid.Nil {
		t.Errorf("task = %s, want none", claims.TaskID)
	}
}

// TestChatTokenRefusesAnUnnamedSession covers the strictness on the chat side: a
// token that says it is for a chat but names no session could never be allowed
// onto a route, so it is refused at parse time.
func TestChatTokenRefusesAnUnnamedSession(t *testing.T) {
	raw, err := sign(tokenClaims{
		RegisteredClaims: lifetime(uuid.New(), time.Minute),
		Scope:            ScopeChat,
	}, tokenTestSecret)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	if _, err := ParseTokenClaims(raw, tokenTestSecret); err == nil {
		t.Fatal("a chat token with no session was accepted")
	}
}

// TestTwoChatTokensOfTheSameSecondDiffer covers the id claim: a token reissued
// inside the second the last one was signed in still differs from it, so a
// caller comparing tokens sees the replacement.
func TestTwoChatTokensOfTheSameSecondDiffer(t *testing.T) {
	userID, sessionID := uuid.New(), uuid.New()

	first, err := SignChatToken(userID, sessionID, tokenTestSecret, time.Minute)
	if err != nil {
		t.Fatalf("SignChatToken: %v", err)
	}
	second, err := SignChatToken(userID, sessionID, tokenTestSecret, time.Minute)
	if err != nil {
		t.Fatalf("SignChatToken: %v", err)
	}

	if first == second {
		t.Fatal("two chat tokens for the same session are identical")
	}
}

package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/service"
)

// skillsRouterWithRoutes builds a router carrying the marketplace routes with no
// authentication in front of them, so a test can reach the handlers without a
// database.
func skillsRouterWithRoutes(t *testing.T) *gin.Engine {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("middlewares.user", &repository.User{ID: uuid.New(), Username: "skills-test"})
		c.Next()
	})
	group := router.Group("/api/skills")
	group.GET("", ListSkills)
	group.POST("", UploadSkill)
	group.GET("/:name/download", DownloadSkill)
	group.DELETE("/:name", DeleteSkill)
	return router
}

// multipartFile builds a body carrying one file field, the shape the upload
// route reads.
func multipartFile(t *testing.T, field, name string, content []byte) (*bytes.Buffer, string) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile(field, name)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return body, writer.FormDataContentType()
}

// TestSkillRoutesAreRegistered covers the routing shape a client installs from:
// a 404 here would mean the path is absent, anything else means it reached the
// handler and only failed on the missing database or the missing user.
func TestSkillRoutesAreRegistered(t *testing.T) {
	router := skillsRouterWithRoutes(t)

	// Only the paths that answer before they touch the database are exercised
	// here: no connection is installed, so a listing or a download would panic
	// rather than answering. A wrong path answers 404 instead, which is what the
	// test is looking for.
	for _, scenario := range [][2]string{
		{http.MethodDelete, "/api/skills/Bad_Name"},
		{http.MethodGet, "/api/skills/Bad_Name/download"},
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(scenario[0], scenario[1], nil)
		router.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusNotFound {
			t.Errorf("%s %s is not registered", scenario[0], scenario[1])
		}
	}
}

// TestUploadSkillRejectsABodyWithoutAFile covers the first check the handler
// makes, before any archive parsing.
func TestUploadSkillRejectsABodyWithoutAFile(t *testing.T) {
	router := skillsRouterWithRoutes(t)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/skills", bytes.NewBufferString("{}"))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	var body map[string]map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not json: %v", err)
	}
	if body["error"]["code"] != "BAD_REQUEST" {
		t.Errorf("code = %q, want BAD_REQUEST", body["error"]["code"])
	}
}

// TestUploadSkillRejectsAnArchiveThatIsNotAZip covers the refusal happening
// before anything is stored.
func TestUploadSkillRejectsAnArchiveThatIsNotAZip(t *testing.T) {
	router := skillsRouterWithRoutes(t)
	body, ctype := multipartFile(t, "file", "skill.zip", []byte("not a zip"))

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/skills", body)
	request.Header.Set("Content-Type", ctype)
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("not a zip")) {
		t.Errorf("body = %q, want the zip complaint", recorder.Body.String())
	}
}

// TestAMissingArchiveAnswers404 covers the mapping: a skill whose file is gone
// is a missing resource, not a server fault, so the client is told to stop
// retrying instead of seeing the generic internal error.
func TestAMissingArchiveAnswers404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)

	abortError(context, service.ErrSkillArchiveMissing)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("NOT_FOUND")) {
		t.Errorf("body = %q, want the NOT_FOUND code", recorder.Body.String())
	}
}

// TestDeleteSkillRejectsANameThatIsNotASlug covers the whitelist on the path
// parameter, which is the last gate before the name becomes a file name.
func TestDeleteSkillRejectsANameThatIsNotASlug(t *testing.T) {
	router := skillsRouterWithRoutes(t)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodDelete, "/api/skills/Bad_Name", nil)
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}

package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"rqark-data-cloud/internal/middlewares"
	"rqark-data-cloud/internal/repository"
	"rqark-data-cloud/internal/service"
	"rqark-data-cloud/internal/utils"
)

// maxSkillMultipartBytes bounds the whole multipart body, so a client that
// streams an endless upload is cut off before the archive limit is even asked.
const maxSkillMultipartBytes = 34 * 1024 * 1024

// SkillDTO is one skill in its wire form. The uploader is left out: the
// marketplace is one catalogue, not a per-user list.
type SkillDTO struct {
	Name        string    `json:"name" example:"pdf-forms"`
	Description string    `json:"description" example:"fill and flatten AcroForm PDFs"`
	Version     string    `json:"version" example:"1.0.0"`
	SizeBytes   int64     `json:"size_bytes" example:"4096"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// SkillList is the marketplace listing. can_manage is the caller's own right to
// upload and delete, so a non-admin client can hide the controls instead of
// firing a request that is certain to answer 403.
type SkillList struct {
	Items     []SkillDTO `json:"items"`
	CanManage bool       `json:"can_manage" example:"false"`
}

// toSkillDTO converts a stored row into its wire form.
func toSkillDTO(skill *repository.Skill) SkillDTO {
	return SkillDTO{
		Name:        skill.Name,
		Description: skill.Description,
		Version:     skill.Version,
		SizeBytes:   skill.SizeBytes,
		CreatedAt:   skill.CreatedAt,
		UpdatedAt:   skill.UpdatedAt,
	}
}

// ListSkills returns the whole marketplace.
//
//	@Summary		List skills
//	@Description	Returns every skill in the marketplace, ordered by name. The archives are never unpacked here: the description and version were read out of each SKILL.md at upload time. can_manage tells the caller whether it may upload and delete.
//	@Tags			skills
//	@Security		BearerAuth
//	@Produce		json
//	@Success		200	{object}	SkillList
//	@Failure		401	{object}	utils.ErrorResponse
//	@Failure		500	{object}	utils.ErrorResponse
//	@Router			/skills [get]
func ListSkills(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}

	skills, err := service.ListSkills(c.Request.Context())
	if err != nil {
		abortError(c, err)
		return
	}

	items := make([]SkillDTO, 0, len(skills))
	for i := range skills {
		items = append(items, toSkillDTO(&skills[i]))
	}
	// Writing demands an access token, so a superuser holding only an API key
	// cannot manage the marketplace and is told so here.
	_, byAPIKey := middlewares.CurrentAPIKeyID(c)
	c.JSON(http.StatusOK, SkillList{Items: items, CanManage: actor.IsSuperuser && !byAPIKey})
}

// UploadSkill stores one skill archive.
//
//	@Summary		Upload a skill
//	@Description	Stores a zip archive as one marketplace skill. The archive is kept as it arrived and is never unpacked: only its central directory is read, to take the name, description and version from its SKILL.md. Uploading a name that already exists replaces the archive and its metadata.
//	@Tags			skills
//	@Security		BearerAuth
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			file	formData	file	true	"the skill archive, a zip with a SKILL.md in it"
//	@Success		201	{object}	SkillDTO
//	@Failure		400	{object}	utils.ErrorResponse
//	@Failure		401	{object}	utils.ErrorResponse
//	@Failure		403	{object}	utils.ErrorResponse
//	@Failure		413	{object}	utils.ErrorResponse
//	@Failure		500	{object}	utils.ErrorResponse
//	@Router			/skills [post]
func UploadSkill(c *gin.Context) {
	actor, ok := middlewares.CurrentUser(c)
	if !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSkillMultipartBytes)
	file, err := c.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			utils.Abort(c, utils.PayloadTooLarge, "The archive is larger than the 32 MiB limit.")
			return
		}
		if errors.Is(err, http.ErrMissingFile) {
			abortBadRequest(c, "A file field named file is required.")
			return
		}
		utils.Abort(c, utils.BadRequest, "The multipart body is malformed or too large.")
		return
	}

	handle, err := file.Open()
	if err != nil {
		utils.Abort(c, utils.BadRequest, "The uploaded file cannot be read.")
		return
	}
	defer handle.Close()

	data, err := io.ReadAll(io.LimitReader(handle, maxSkillMultipartBytes))
	if err != nil {
		utils.Abort(c, utils.BadRequest, "The uploaded file cannot be read.")
		return
	}

	skill, err := service.UploadSkill(c.Request.Context(), actor.ID, service.UploadSkillInput{Archive: data})
	if err != nil {
		abortError(c, err)
		return
	}

	c.Header("Location", "/api/skills/"+skill.Name+"/download")
	c.JSON(http.StatusCreated, toSkillDTO(skill))
}

// DownloadSkill serves the original archive.
//
//	@Summary		Download a skill archive
//	@Description	Returns the zip exactly as it was uploaded, as an attachment, so a client can install it without the marketplace ever unpacking it.
//	@Tags			skills
//	@Security		BearerAuth
//	@Produce		application/zip
//	@Param			name	path		string	true	"skill name"
//	@Success		200		{file}		binary
//	@Failure		400		{object}	utils.ErrorResponse
//	@Failure		401		{object}	utils.ErrorResponse
//	@Failure		404		{object}	utils.ErrorResponse
//	@Failure		500		{object}	utils.ErrorResponse
//	@Router			/skills/{name}/download [get]
func DownloadSkill(c *gin.Context) {
	if _, ok := middlewares.CurrentUser(c); !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}

	name := c.Param("name")
	if _, err := service.GetSkill(c.Request.Context(), name); err != nil {
		abortError(c, err)
		return
	}
	data, err := service.ReadSkillArchive(name)
	if err != nil {
		abortError(c, err)
		return
	}

	c.Header("Content-Disposition", "attachment; filename=\""+name+".zip\"")
	c.Header("Content-Length", strconv.Itoa(len(data)))
	c.Data(http.StatusOK, "application/zip", data)
}

// DeleteSkill removes one skill.
//
//	@Summary		Delete a skill
//	@Description	Removes one marketplace skill and its archive.
//	@Tags			skills
//	@Security		BearerAuth
//	@Param			name	path	string	true	"skill name"
//	@Success		204
//	@Failure		400	{object}	utils.ErrorResponse
//	@Failure		401	{object}	utils.ErrorResponse
//	@Failure		403	{object}	utils.ErrorResponse
//	@Failure		404	{object}	utils.ErrorResponse
//	@Failure		500	{object}	utils.ErrorResponse
//	@Router			/skills/{name} [delete]
func DeleteSkill(c *gin.Context) {
	if _, ok := middlewares.CurrentUser(c); !ok {
		utils.Abort(c, utils.Unauthorized, "Authentication credentials were not provided.")
		return
	}

	if err := service.DeleteSkill(c.Request.Context(), c.Param("name")); err != nil {
		abortError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// SkillsRouter registers the marketplace routes. Reading is open to any signed
// in caller because every user installs from the same catalogue; writing is
// superuser only, with an access token rather than an API key.
func SkillsRouter(r *gin.Engine) {
	readers := r.Group("/api/skills", authOrAPIKey())
	readers.GET("", ListSkills)
	readers.GET("/:name/download", DownloadSkill)

	admin := r.Group("/api/skills", superuserRequired()...)
	admin.POST("", UploadSkill)
	admin.DELETE("/:name", DeleteSkill)
}

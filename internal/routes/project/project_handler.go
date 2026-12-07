package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"uuid"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/middleware"
	"github.com/JuszJo/api-reliability/internal/response"
	"github.com/JuszJo/api-reliability/internal/slug"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type routeContext struct {
	queries   *database.Queries
	jwtSecret string
}

func NewRouteContext(queries *database.Queries, jwtSecret string) *routeContext {
	return &routeContext{queries: queries, jwtSecret: jwtSecret}
}

type createProjectRequestBody struct {
	Name string `json:"name"`
}

func (r_ctx *routeContext) HandleCreateProject(w http.ResponseWriter, r *http.Request) {
	var body createProjectRequestBody

	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}

	UserId, _ := uuid.Parse(claims.UserID)

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})

		return
	}

	if body.Name == "" {
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "Name field is empty"})

		return
	}

	var pgErr *pgconn.PgError
	slug := slug.Make(body.Name)
	candidate := slug

	for attempt := 0; attempt < 10; attempt++ {
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%d", slug, attempt+1)
		}

		project, err := r_ctx.queries.CreateProject(r.Context(), database.CreateProjectParams{
			UserID: UserId,
			Name:   body.Name,
			Slug:   candidate,
		})
		if err == nil {
			// Created cleanly
			response.WriteJSON(w, http.StatusOK, response.DataResponse{Message: "success", Data: map[string]any{
				"id":         project.ID,
				"user_id":    project.UserID,
				"name":       project.Name,
				"slug":       project.Slug,
				"type":       project.Type,
				"created_at": project.CreatedAt,
				"updated_at": project.UpdatedAt,
			}})
			return
		}

		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			continue
		}

		response.WriteJSONError(w, http.StatusInternalServerError, "failed to create project")
		return
	}
}

func (r_ctx *routeContext) HandleGetProject(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}

	projectId, err := uuid.Parse(r.PathValue("id"))

	if err != nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "invalid projectId")
		return
	}

	UserId, _ := uuid.Parse(claims.UserID)

	project, err := r_ctx.queries.GetUserProjectByID(r.Context(), database.GetUserProjectByIDParams{ID: projectId, UserID: UserId})

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			response.WriteJSON(w, http.StatusNotFound, map[string]string{"message": "not found"})
			return
		}

		log.Println(err)
		response.WriteJSONError(w, http.StatusInternalServerError, "Something went wrong")
		return
	}

	response.WriteJSON(w, http.StatusOK, response.DataResponse{
		Message: "success",
		Data: map[string]any{
			"id":         project.ID,
			"user_id":    project.UserID,
			"name":       project.Name,
			"slug":       project.Slug,
			"type":       project.Type,
			"created_at": project.CreatedAt,
			"updated_at": project.UpdatedAt,
		},
	})
}

type ProjectResponse struct {
	ID        uuid.UUID            `json:"id"`
	UserID    uuid.UUID            `json:"user_id"`
	Name      string               `json:"name"`
	Slug      string               `json:"slug"`
	Type      database.ProjectType `json:"type"`
	CreatedAt pgtype.Timestamptz   `json:"created_at"`
	UpdatedAt pgtype.Timestamptz   `json:"updated_at"`
}

func (r_ctx *routeContext) HandleGetProjects(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())

	if !ok || claims == nil {
		response.WriteJSONError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}

	UserId, _ := uuid.Parse(claims.UserID)

	projects, err := r_ctx.queries.GetUserProjectsByID(r.Context(), UserId)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			response.WriteJSON(w, http.StatusOK, map[string]any{"message": "success", "data": []database.Project{}})
			return
		}

		log.Println(err)
		response.WriteJSONError(w, http.StatusInternalServerError, "Something went wrong")
		return
	}

	mappedProjects := make([]ProjectResponse, 0, len(projects))

	for _, p := range projects {
		mappedProjects = append(mappedProjects, ProjectResponse{
			ID:        p.ID,
			UserID:    p.UserID,
			Name:      p.Name,
			Slug:      p.Slug,
			Type:      p.Type,
			CreatedAt: p.CreatedAt,
			UpdatedAt: p.UpdatedAt,
		})
	}

	response.WriteJSON(w, http.StatusOK, response.DataResponse{
		Message: "success",
		Data:    mappedProjects,
	})
}

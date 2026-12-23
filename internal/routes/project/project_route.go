package project

import (
	"net/http"

	"github.com/JuszJo/api-reliability/internal/middleware"
)

func RegisterRoutes(mux *http.ServeMux, r_ctx *routeContext) {
	requireAuth := middleware.RequireAuth(r_ctx.jwtSecret)
	withAuth := func(fn http.HandlerFunc) http.Handler {
		return requireAuth(fn)
	}

	mux.Handle("GET /projects", withAuth(r_ctx.HandleGetProjects))
	mux.Handle("GET /projects/{id}", withAuth(r_ctx.HandleGetProject))

	mux.Handle("POST /projects", withAuth(r_ctx.HandleCreateProject))

	// mux.Handle("PATCH /projects", withAuth(r_ctx.HandleSetConfig))
}

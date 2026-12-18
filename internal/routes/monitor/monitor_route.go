package monitor

import (
	"net/http"

	"github.com/JuszJo/api-reliability/internal/middleware"
)

func RegisterRoutes(mux *http.ServeMux, r_ctx *routeContext) {
	requireAuth := middleware.RequireAuth(r_ctx.jwtSecret)
	withAuth := func(fn http.HandlerFunc) http.Handler {
		return requireAuth(fn)
	}

	mux.Handle("GET /monitors", withAuth(r_ctx.HandleGetMonitors))

	mux.Handle("POST /monitors", withAuth(r_ctx.HandleCreateMonitor))

	mux.Handle("PATCH /monitors/{monitorId}/status", withAuth(r_ctx.HandleSetMonitorActive))
}

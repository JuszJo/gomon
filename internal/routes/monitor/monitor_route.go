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

	mux.Handle("GET /projects/{projectId}/monitors", withAuth(r_ctx.HandleGetMonitors))
	mux.Handle("GET /projects/{projectId}/monitors/{monitorId}", withAuth(r_ctx.HandleGetSingleMonitor))
	mux.Handle("GET /projects/{projectId}/monitors/{monitorId}/stats", withAuth(r_ctx.HandleGetMonitorStats))
	mux.Handle("GET /projects/{projectId}/monitors/{monitorId}/series", withAuth(r_ctx.HandleGetMonitorSeries))
	mux.Handle("GET /projects/{projectId}/monitors/{monitorId}/uptime", withAuth(r_ctx.HandleGetMonitorUptimeTimeline))

	mux.Handle("POST /projects/{projectId}/monitors", withAuth(r_ctx.HandleCreateMonitor))

	mux.Handle("PATCH /projects/{projectId}/monitors/{monitorId}/status", withAuth(r_ctx.HandleSetMonitorActive))
}

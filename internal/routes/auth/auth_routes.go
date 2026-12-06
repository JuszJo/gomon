package auth

import (
	"net/http"

	"github.com/JuszJo/api-reliability/internal/middleware"
)

func RegisterRoutes(mux *http.ServeMux, r_ctx *routeContext) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	mux.HandleFunc("POST /signup", r_ctx.Signup)
	mux.HandleFunc("POST /login", r_ctx.Login)

	requireAuth := middleware.RequireAuth(r_ctx.jwtSecret)
	withAuth := func(fn http.HandlerFunc) http.Handler {
		return requireAuth(fn)
	}

	mux.Handle("GET /profile", withAuth(r_ctx.GetProfile))
}

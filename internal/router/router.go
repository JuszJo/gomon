package router

import (
	"net/http"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/auth"
	"github.com/JuszJo/api-reliability/internal/database"
)

func RegisterRoutes(mux *http.ServeMux, envLoader *config.EnvLoader, queries *database.Queries) {
	jwtSecret := envLoader.MustGetEnv(config.EnvJWTSecret)

	AuthRoute := auth.NewRouteContext(queries, jwtSecret, 24*time.Hour)

	auth.RegisterRoutes(mux, AuthRoute)
}

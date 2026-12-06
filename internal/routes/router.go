package routes

import (
	"net/http"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/routes/auth"
)

func RegisterRoutes(mux *http.ServeMux, envLoader *config.EnvLoader, queries *database.Queries) {
	jwtSecret := envLoader.MustGetEnv(config.EnvJWTSecret)

	AuthRoute := auth.NewRouteContext(queries, jwtSecret, 24*time.Hour)

	auth.RegisterRoutes(mux, AuthRoute)
}

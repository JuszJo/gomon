package routes

import (
	"net/http"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/routes/auth"
	"github.com/JuszJo/api-reliability/internal/routes/project"
)

func RegisterRoutes(mux *http.ServeMux, envConfig config.EnvConfig, queries *database.Queries) {
	jwtSecret := envConfig.JWTSecret

	AuthRoute := auth.NewRouteContext(queries, jwtSecret, 24*time.Hour)
	ProjectRoute := project.NewRouteContext(queries, jwtSecret)

	auth.RegisterRoutes(mux, AuthRoute)
	project.RegisterRoutes(mux, ProjectRoute)
}

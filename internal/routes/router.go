package routes

import (
	"net/http"
	"time"

	"github.com/JuszJo/api-reliability/cmd/config"
	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/routes/auth"
	"github.com/JuszJo/api-reliability/internal/routes/monitor"
	"github.com/JuszJo/api-reliability/internal/routes/project"
	"github.com/JuszJo/api-reliability/internal/routes/test"
	"github.com/jackc/pgx/v5/pgxpool"
)

func RegisterRoutes(mux *http.ServeMux, envConfig config.EnvConfig, queries *database.Queries, pool *pgxpool.Pool) {
	jwtSecret := envConfig.JWTSecret

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	AuthRoute := auth.NewRouteContext(queries, jwtSecret, 24*time.Hour)
	ProjectRoute := project.NewRouteContext(queries, jwtSecret)
	MonitorRoute := monitor.NewRouteContext(queries, jwtSecret, pool)
	TestRoute := test.NewRouteContext(queries, jwtSecret, pool)

	auth.RegisterRoutes(mux, AuthRoute)
	project.RegisterRoutes(mux, ProjectRoute)
	monitor.RegisterRoutes(mux, MonitorRoute)

	if envConfig.NodeENV == "development" {
		test.RegisterRoutes(mux, TestRoute)
	}
}

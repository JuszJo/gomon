package project

import "github.com/JuszJo/api-reliability/internal/database"

type routeContext struct {
	queries *database.Queries
}

func NewRouteContext(queries *database.Queries) *routeContext {
	return &routeContext{queries: queries}
}

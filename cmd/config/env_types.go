package config

type envName string

const (
	EnvDatabaseURL envName = "DATABASE_URL"
	EnvJWTSecret   envName = "JWT_SECRET"
)

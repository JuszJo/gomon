package config

type EnvConfig struct {
	DatabaseURL string
	JWTSecret   string
}

func New() EnvConfig {
	var cfg EnvConfig

	loader := &envLoader{envs: []env{
		{Name: "DATABASE_URL", Target: &cfg.DatabaseURL},
		{Name: "JWT_SECRET", Target: &cfg.JWTSecret},
	}}

	loader.initEnvs()

	return cfg
}

package config

type EnvConfig struct {
	DatabaseURL string
	JWTSecret   string
	NodeENV     string
}

func New() EnvConfig {
	var cfg EnvConfig

	loader := &envLoader{envs: []env{
		{Name: "DATABASE_URL", Target: &cfg.DatabaseURL},
		{Name: "JWT_SECRET", Target: &cfg.JWTSecret},
		{Name: "NODE_ENV", Target: &cfg.NodeENV},
	}}

	loader.initEnvs()

	return cfg
}

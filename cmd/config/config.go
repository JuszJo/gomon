package config

type EnvConfig struct {
	DatabaseURL         string
	JWTSecret           string
	NodeENV             string
	DatabaseListenerURL string
	PGProvider          string
	ListenerTable       string
	WorkerQueueName     string
	ServerMode          string
}

func New() EnvConfig {
	var cfg EnvConfig

	loader := &envLoader{envs: []env{
		{Name: "DATABASE_URL", Target: &cfg.DatabaseURL},
		{Name: "JWT_SECRET", Target: &cfg.JWTSecret},
		{Name: "NODE_ENV", Target: &cfg.NodeENV},
		{Name: "DATABASE_LISTENER_URL", Target: &cfg.DatabaseListenerURL},
		{Name: "PG_PROVIDER", Target: &cfg.PGProvider},
		{Name: "LISTENER_TABLE", Target: &cfg.ListenerTable},
		{Name: "WORKER_QUEUE_NAME", Target: &cfg.WorkerQueueName},
		{Name: "SERVER_MODE", Target: &cfg.ServerMode},
	}}

	loader.initEnvs()

	return cfg
}

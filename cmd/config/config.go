package config

type EnvConfig struct {
	DatabaseURL         string
	JWTSecret           string
	AppENV              string
	DatabaseListenerURL string
	PGProvider          string
	ListenerTable       string
	WorkerQueueName     string
	ServerMode          string
	UserAgent           string
}

func New() EnvConfig {
	var cfg EnvConfig

	loader := &envLoader{envs: []env{
		{Name: "DATABASE_URL", Target: &cfg.DatabaseURL},
		{Name: "JWT_SECRET", Target: &cfg.JWTSecret},
		{Name: "APP_ENV", Target: &cfg.AppENV},
		{Name: "DATABASE_LISTENER_URL", Target: &cfg.DatabaseListenerURL},
		{Name: "PG_PROVIDER", Target: &cfg.PGProvider},
		{Name: "LISTENER_TABLE", Target: &cfg.ListenerTable},
		{Name: "WORKER_QUEUE_NAME", Target: &cfg.WorkerQueueName},
		{Name: "SERVER_MODE", Target: &cfg.ServerMode},
		{Name: "USER_AGENT", Target: &cfg.UserAgent},
	}}

	loader.initEnvs()

	return cfg
}

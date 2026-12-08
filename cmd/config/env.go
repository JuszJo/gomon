package config

import (
	"log"
	"os"
)

type env struct {
	Name     string
	Target   *string
	Optional bool
}

type envLoader struct {
	envs []env
}

func (el *envLoader) initEnvs() {
	for _, e := range el.envs {
		envValue := os.Getenv(e.Name)

		if envValue == "" && !e.Optional {
			log.Panicf("%s is a required environmental variable\n", e.Name)
		}

		if e.Target != nil {
			*e.Target = envValue
		}
	}
}

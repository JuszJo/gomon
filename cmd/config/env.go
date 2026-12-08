package config

import (
	"log"
	"os"
)

type Env struct {
	Name     envName
	Value    string
	Optional bool
}

type EnvLoader struct {
	envs []Env
}

func New(envs []Env) *EnvLoader {
	loader := &EnvLoader{envs: envs}

	loader.initEnvs()

	return loader
}

func (el *EnvLoader) MustGetEnv(name envName) string {
	for _, v := range el.envs {
		if name == v.Name {
			return v.Value
		}
	}

	log.Panicf("%s not found in list of registered environmental variables\n", name)

	return ""
}

func (el *EnvLoader) initEnvs() {
	for i := range el.envs {
		env := os.Getenv(string(el.envs[i].Name))

		if env == "" && !el.envs[i].Optional {
			log.Panicf("%s is a required environmental variable\n", el.envs[i].Name)
		} else {
			el.envs[i].Value = env
		}
	}
}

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
	Envs []Env
}

func New(envs []Env) *EnvLoader {
	loader := &EnvLoader{Envs: envs}

	loader.InitEnvs()

	return loader
}

func (el *EnvLoader) MustGetEnv(name envName) string {
	for _, v := range el.Envs {
		if name == v.Name {
			return v.Value
		}
	}

	log.Panicf("%s not found in list of registered environmental variables\n", name)

	return ""
}

func (el *EnvLoader) InitEnvs() {
	for i := range el.Envs {
		env := os.Getenv(string(el.Envs[i].Name))

		if env == "" && !el.Envs[i].Optional {
			log.Panicf("%s is a required environmental variable\n", el.Envs[i].Name)
		} else {
			el.Envs[i].Value = env
		}
	}
}

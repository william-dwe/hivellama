// Package entity holds shared types and what they can answer about themselves.
package entity

import "strings"

type ModelType string

const (
	TypeChat      ModelType = "chat"
	TypeEmbedding ModelType = "embedding"
	TypeSystemOne ModelType = "systemone"
)

// Endpoints maps each inference path to the only model type it accepts.
var Endpoints = map[string]ModelType{
	"/v1/chat/completions": TypeChat,
	"/v1/embeddings":       TypeEmbedding,
	"/v1/systemone":        TypeSystemOne,
}

func (t ModelType) Valid() bool {
	return t == TypeChat || t == TypeEmbedding || t == TypeSystemOne
}

// Model is one entry of hive.yaml.
type Model struct {
	Name       string
	Type       ModelType
	Workers    []string
	KeepLoaded bool
	// SizeGB is optional; it lets the hub check fit before any download.
	SizeGB float64
}

// CanonicalName adds Ollama's implicit ":latest" tag.
func CanonicalName(name string) string {
	if name == "" || strings.Contains(name[strings.LastIndex(name, "/")+1:], ":") {
		return name
	}
	return name + ":latest"
}

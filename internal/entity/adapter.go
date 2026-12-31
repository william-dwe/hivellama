package entity

type Strategy string

const (
	StrategyFallback   Strategy = "fallback"    // in order, until one answers
	StrategyRoundRobin Strategy = "round_robin" // take turns, then fall back
)

// Combo is one model name that stands for several.
type Combo struct {
	Name     string   `json:"name"`
	Models   []string `json:"models"`
	Strategy Strategy `json:"strategy"`
}

// VisionAdapter lists the models that take over a request with images when the
// one asked for cannot read them.
type VisionAdapter struct {
	Enabled bool     `json:"enabled"`
	Models  []string `json:"models"`
}

type Adapters struct {
	Combos []Combo       `json:"combos"`
	Vision VisionAdapter `json:"vision"`
}

// ModelDetails is what Ollama says about a downloaded model.
type ModelDetails struct {
	Family        string   `json:"family"`
	ParameterSize string   `json:"parameter_size"`
	Quantization  string   `json:"quantization"`
	ContextLength int      `json:"context_length"`
	Capabilities  []string `json:"capabilities"`
}

package entity

import "time"

// Request is one inference request as the hub saw it.
type Request struct {
	Time   time.Time `json:"time"`
	Model  string    `json:"model"`  // the one that served, else the one asked for
	Worker string    `json:"worker"` // empty when none answered
	Key    string    `json:"key"`    // name of the client key
	Status int       `json:"status"`
	// DurationMS is the whole request; GenerateMS only the part that produced
	// the completion, which is what speed is measured over.
	DurationMS       int64 `json:"duration_ms"`
	GenerateMS       int64 `json:"generate_ms"`
	PromptTokens     int   `json:"prompt_tokens"`
	CompletionTokens int   `json:"completion_tokens"`
}

// UsageTotal adds up the requests of one day, model, worker and key.
type UsageTotal struct {
	Day              string `json:"day"` // UTC, YYYY-MM-DD
	Model            string `json:"model"`
	Worker           string `json:"worker"`
	Key              string `json:"key"`
	Requests         int    `json:"requests"`
	Errors           int    `json:"errors"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	// Speed is SpeedTokens per SpeedMS, over requests that reported tokens.
	SpeedTokens int   `json:"speed_tokens"`
	SpeedMS     int64 `json:"speed_ms"`
}

type Usage struct {
	Totals []UsageTotal `json:"totals"`
	Recent []Request    `json:"recent"` // newest first
}

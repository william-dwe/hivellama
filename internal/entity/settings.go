package entity

// Settings are what the admin can change from the dashboard.
type Settings struct {
	SessionHours int `json:"session_hours"` // how long a sign-in lasts
	UsageDays    int `json:"usage_days"`    // how long daily totals are kept
	// CountStreamTokens asks Ollama for the token counts of streamed replies.
	CountStreamTokens bool `json:"count_stream_tokens"`
}

func DefaultSettings() Settings {
	return Settings{SessionHours: 24, UsageDays: 30, CountStreamTokens: true}
}

func (s Settings) Valid() bool {
	return s.SessionHours >= 1 && s.SessionHours <= 720 && s.UsageDays >= 1 && s.UsageDays <= 90
}

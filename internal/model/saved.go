package model

import "time"

// SavedQueries are the texts of query tabs, kept so that nothing that somebody
// wrote is lost when the program ends.
type SavedQueries struct {
	// Off keeps nothing on disk: a text can hold a secret.
	Off     bool         `json:"off"`
	Queries []SavedQuery `json:"queries"`
}

type SavedQuery struct {
	Title    string     `json:"title"`
	Profile  ProfileID  `json:"profile"`
	Database DatabaseID `json:"database"`
	// Place names the connection and the database in words, for when the
	// connection was removed.
	Place  string     `json:"place"`
	Text   string     `json:"text"`
	Closed *time.Time `json:"closed"` // nil for a tab that is open
	// Suggested is set for a text that an assistant suggested, so that the
	// tab still says so after a restart.
	Suggested *SuggestedBy `json:"suggested,omitempty"`
}

// SuggestedBy is what an assistant said of itself and of its suggestion, in
// its own words.
type SuggestedBy struct {
	Assistant string `json:"assistant"`
	Why       string `json:"why"`
}

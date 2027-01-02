package repositories

import "context"

type Query struct {
	Namespace string
	Kind      string
	Cursor    string
	Limit     int
	From      string
	To        string
}

type Entry struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Actor     string `json:"actor,omitempty"`
	Resource  string `json:"resource,omitempty"`
	Verb      string `json:"verb,omitempty"`
	Time      string `json:"time,omitempty"`
	Message   string `json:"message,omitempty"`
}

type Page struct {
	Items    []Entry `json:"items"`
	Continue string  `json:"continue,omitempty"`
	Stale    bool    `json:"stale,omitempty"`
}

type HistoryRepository interface {
	List(ctx context.Context, q Query) (Page, error)
}

type ProviderConfig struct {
	HistoryURL string
	BucketURL  string
	Token      string
}

package services

// SettingsReader reads install settings used by audit retention policy.
type SettingsReader interface {
	GetSetting(key string) (string, error)
}

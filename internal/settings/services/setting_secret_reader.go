package services

type SettingSecretReader interface {
	ReadSecret(key string) (string, error)
}

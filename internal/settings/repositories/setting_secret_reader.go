package repositories

type SettingSecretReader interface {
	ReadSealedSecret(key string) ([]byte, error)
}

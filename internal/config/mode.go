package config

// Mode is the instance's access model: the local single-owner product or
// the deployed multi-user web app. It is independent of the storage
// backends (ADR 0025); the store still verifies the mode persisted in the
// database before the app can use it.
type Mode string

const (
	ModeLocal    Mode = "local"
	ModeDeployed Mode = "deployed"
)

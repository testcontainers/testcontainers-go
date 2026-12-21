package iggy

import (
	"errors"
	"strings"

	"github.com/testcontainers/testcontainers-go"
)

// connectionStringDelimiters can't be part of the credentials, because Iggy
// connection strings have no escaping.
const connectionStringDelimiters = ":@/?#"

// WithCredentials sets the name and the password of the root user.
// The default is "iggy" for both.
func WithCredentials(username, password string) testcontainers.CustomizeRequestOption {
	return testcontainers.WithEnv(map[string]string{
		usernameEnv: username,
		passwordEnv: password,
	})
}

// validateCredentials checks the final environment after all request options have been applied.
func validateCredentials(req *testcontainers.GenericContainerRequest) error {
	username, password := req.Env[usernameEnv], req.Env[passwordEnv]
	if len(username) < 3 || len(username) > 50 {
		return errors.New("username must be between 3 and 50 bytes")
	}
	if len(password) < 3 || len(password) > 100 {
		return errors.New("password must be between 3 and 100 bytes")
	}
	if strings.ContainsAny(username+password, connectionStringDelimiters) {
		return errors.New("username and password must not contain any of " + connectionStringDelimiters)
	}
	return nil
}

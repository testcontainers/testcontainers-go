package vmauth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmopt"
)

// authConfig is the subset of the vmauth auth config built by the typed
// options. It is marshalled with encoding/json: JSON is valid YAML, and vmauth
// parses the auth config as YAML.
type authConfig struct {
	Users            []userInfo `json:"users,omitempty"`
	UnauthorizedUser *userInfo  `json:"unauthorized_user,omitempty"`
}

// Encode percent signs as JSON escapes so vmauth reads typed credentials and
// URLs literally when it expands "%{ENV_VAR}" before parsing YAML.
func (c *authConfig) marshal() ([]byte, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}

	return bytes.ReplaceAll(data, []byte("%"), []byte(`\u0025`)), nil
}

func (c *authConfig) addUser(ui userInfo) error {
	if err := validateURLPrefixes(ui.URLPrefix); err != nil {
		return fmt.Errorf("user: %w", err)
	}
	key := ui.basicCredentials()
	for i, user := range c.Users {
		if user.basicCredentials() == key {
			return fmt.Errorf("duplicate credentials for users[%d]", i)
		}
	}
	c.Users = append(c.Users, ui)
	return nil
}

// userInfo is a single entry of the "users" list, or the "unauthorized_user"
// section, of the vmauth auth config.
type userInfo struct {
	Username    string   `json:"username,omitempty"`
	Password    string   `json:"password,omitempty"`
	BearerToken string   `json:"bearer_token,omitempty"`
	URLPrefix   []string `json:"url_prefix"`
}

// validateURLPrefixes checks that at least one backend URL is given and that
// every URL is an absolute http(s) URL, as required by vmauth.
func validateURLPrefixes(urlPrefixes []string) error {
	if len(urlPrefixes) == 0 {
		return errors.New("at least one url prefix is required")
	}

	for i, prefix := range urlPrefixes {
		if err := vmopt.ValidateHTTPURL(fmt.Sprintf("url prefix[%d]", i), prefix); err != nil {
			return err
		}
	}

	return nil
}

// vmauth also accepts a bearer token as a basic-auth username with an empty password.
func (u userInfo) basicCredentials() string {
	if u.BearerToken != "" {
		return u.BearerToken + ":"
	}
	return u.Username + ":" + u.Password
}

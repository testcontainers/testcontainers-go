package postgres

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
)

// endpointContainer is a container that only knows its endpoint.
type endpointContainer struct {
	testcontainers.Container
}

func (endpointContainer) PortEndpoint(context.Context, string, string) (string, error) {
	return "localhost:5432", nil
}

func TestConnectionString(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		c := &PostgresContainer{Container: endpointContainer{}, user: "postgres", password: "password", dbName: "users"}

		connStr, err := c.ConnectionString(context.Background(), "sslmode=disable", "application_name=test")
		require.NoError(t, err)
		require.Equal(t, "postgres://postgres:password@localhost:5432/users?sslmode=disable&application_name=test", connStr)
	})

	for _, value := range []string{"a/b", "a#b", "a?b", "a%b", "a@b", "a:b", "a b"} {
		t.Run(value, func(t *testing.T) {
			c := &PostgresContainer{Container: endpointContainer{}, user: value, password: value, dbName: value}

			connStr, err := c.ConnectionString(context.Background(), "sslmode=disable")
			require.NoError(t, err)

			u, err := url.Parse(connStr)
			require.NoError(t, err)

			password, _ := u.User.Password()
			require.Equal(t, value, u.User.Username())
			require.Equal(t, value, password)
			require.Equal(t, "localhost:5432", u.Host)
			require.Equal(t, "/"+value, u.Path)
			require.Equal(t, "sslmode=disable", u.RawQuery)
		})
	}
}

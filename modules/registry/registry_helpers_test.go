package registry

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cpuguy83/dockercfg"
	"github.com/stretchr/testify/require"
)

func TestGetEndpointWithAuth(t *testing.T) {
	authConfigs, err := DockerAuthConfig("localhost:5000", "testuser", "testpassword")
	require.NoError(t, err)
	auth, err := json.Marshal(dockercfg.Config{AuthConfigs: authConfigs})
	require.NoError(t, err)
	t.Setenv("DOCKER_AUTH_CONFIG", string(auth))

	const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	tests := []struct {
		name         string
		imageRef     string
		wantEndpoint string
	}{
		{
			name:         "tag",
			imageRef:     "localhost:5000/alpine:3.20",
			wantEndpoint: "/v2/alpine/manifests/3.20",
		},
		{
			name:         "digest",
			imageRef:     "localhost:5000/alpine@" + digest,
			wantEndpoint: "/v2/alpine/manifests/" + digest,
		},
		{
			name:         "tag and digest",
			imageRef:     "localhost:5000/alpine:3.20@" + digest,
			wantEndpoint: "/v2/alpine/manifests/" + digest,
		},
		{
			name:         "no tag",
			imageRef:     "localhost:5000/alpine",
			wantEndpoint: "/v2/alpine/manifests/latest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint, image, imageAuth, err := getEndpointWithAuth(context.Background(), tt.imageRef)
			require.NoError(t, err)
			require.Equal(t, tt.wantEndpoint, endpoint)
			require.Equal(t, "alpine", image)
			require.Equal(t, "testuser", imageAuth.Username)
		})
	}
}

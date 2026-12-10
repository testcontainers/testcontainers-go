# Using Kiri

[Kiri](https://runkiri.com) is an open-source container runtime that serves the Docker Engine API.

On macOS, Kiri listens on the `~/.kiri/run/docker.sock` socket. Set the `DOCKER_HOST` environment variable
to point _Testcontainers for Go_ at it:

```bash
export DOCKER_HOST="unix://${HOME}/.kiri/run/docker.sock"
```

If `~/.testcontainers.properties` sets `tc.host`, it takes precedence over `DOCKER_HOST` (see [Docker host detection](../features/configuration.md#docker-host-detection)).
Remove it, or point it at the Kiri socket, when you switch to Kiri.

No other setting is needed: Ryuk, the resource reaper, starts with its default settings, and mapped container
ports are reachable on `localhost`.

As always, remember that environment variables are not persisted unless you add them to the relevant file for your default shell e.g. `~/.zshrc`.

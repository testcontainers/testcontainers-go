# Iggy

Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

## Introduction

The Testcontainers module for [Apache Iggy](https://iggy.apache.org/), a persistent message streaming platform.
The module starts a single-node server with a root user, and exposes its TCP endpoint for the Iggy SDKs and its HTTP API.

## Adding this module to your project dependencies

Please run the following command to add the Iggy module to your Go dependencies:

```
go get github.com/testcontainers/testcontainers-go/modules/iggy
```

## Usage example

<!--codeinclude-->
[Creating an Iggy container](../../modules/iggy/examples_test.go) inside_block:ExampleRun
<!--/codeinclude-->

The following example uses the [Iggy Go SDK](https://github.com/apache/iggy/tree/HEAD/foreign/go) to send a message and read it back:

<!--codeinclude-->
[Connecting the client](../../modules/iggy/examples/examples_test.go) inside_block:connectClient
[Sending and polling a message](../../modules/iggy/examples/examples_test.go) inside_block:sendAndPoll
<!--/codeinclude-->

## Module Reference

### Run function

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The Iggy module exposes one entrypoint function to create the Iggy container, and this function receives three parameters:

```golang
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error)
```

- `context.Context`, the Go context.
- `string`, the Docker image to use.
- `testcontainers.ContainerCustomizer`, a variadic argument for passing options.

#### Image

Use the second argument in the `Run` function to set a valid Docker image.
For example: `Run(context.Background(), "apache/iggy:0.10.0")`.

!!!note
    Iggy uses the `io_uring` interface of the Linux kernel, which the default seccomp profile of Docker blocks.
    The module therefore runs the container with `seccomp=unconfined`, and without a limit on locked memory.

### Container Options

When starting the Iggy container, you can pass options in a variadic way to configure it.

#### WithCredentials

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

Use `iggy.WithCredentials(username, password)` to set the name and the password of the root user. The default is `iggy` for both.

The username must have between 3 and 50 bytes and the password between 3 and 100 bytes. Neither can contain
the characters `:@/?#`, because Iggy connection strings have no escaping.

{% include "../features/common_functional_options_list.md" %}

### Container Methods

The Iggy container exposes the following methods:

#### ConnectionString

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`ConnectionString(ctx)` returns the connection string of the TCP endpoint for the Iggy SDKs, including the credentials
of the root user. For example: `iggy://iggy:iggy@localhost:49153`.

#### HTTPEndpoint

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`HTTPEndpoint(ctx)` returns the URL of the HTTP API. For example: `http://localhost:49154`.

#### Username and Password

- Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

`Username()` and `Password()` return the credentials of the root user.

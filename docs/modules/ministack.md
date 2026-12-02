# MiniStack

Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

## Introduction

The Testcontainers module for [MiniStack](http://ministack.org/) is _"the best AWS emulator & LocalStack alternative"_, to develop and test your cloud and serverless apps without actually using the cloud.

## Adding this module to your project dependencies

Please run the following command to add the MiniStack module to your Go dependencies:

```
go get github.com/testcontainers/testcontainers-go/modules/ministack
```

## Usage example

Running MiniStack as a stand-in for multiple AWS services during a test:

<!--codeinclude-->
[Creating a MiniStack container](../../modules/ministack/examples_test.go) inside_block:runministackContainer
<!--/codeinclude-->

Environment variables listed in [Ministack's README](https://github.com/ministackorg/ministack#configurations) may be used to customize Ministack's configuration. 
Use the `testcontainers.WithEnv` option when creating the `Container` to apply those variables.

## Module Reference

### Run function

Not available until the next release <a href="https://github.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>

The MiniStack module exposes one single function to create the MiniStack container, and this function receives three parameters:

```golang
func Run(ctx context.Context, img string, opts ...testcontainers.ContainerCustomizer) (*Container, error)
```

- `context.Context`, the Go context.
- `string`, the Docker image to use.
- `testcontainers.ContainerCustomizer`, a variadic argument for passing options.

#### Image

Use the second argument in the `Run` function to set a valid Docker image.
In example: `Run(context.Background(), "ministackorg/ministack:latest")`.

### Container Options

When starting the Ministack container, you can pass options in a variadic way to configure it.

{% include "../features/common_functional_options_list.md" %}

## Accessing hostname-sensitive services

Some Ministack APIs, such as SQS, require the container to be aware of the hostname that it is accessible on - for example, for construction of queue URLs in responses.

Testcontainers preserves an explicitly configured `MINISTACK_HOST`. Otherwise, it configures the variable only when a custom network alias is available:

* when running the Ministack container without a custom network alias, `MINISTACK_HOST` is left unset. Ministack can then reflect the request's `Host` header in supported hostname-sensitive responses, so SQS queue URLs returned to test-host clients use the mapped port for port `4566`.

* when running the Ministack container [with a custom network defined](/features/networking/#advanced-networking), it is expected that all calls to the container will be **from other containers on that network**. `MINISTACK_HOST` will be set to the *last* network alias that has been configured for the Ministack container.

    <!--codeinclude-->
    [Ministack container running with a custom network](../../modules/ministack/examples_test.go) inside_block:ministackWithNetwork
    <!--/codeinclude-->

* Other usage scenarios, such as where the Ministack container is used from both the test host and containers on a custom network, are not automatically supported. If you have this use case, you should set `MINISTACK_HOST` manually.

## Examples using the AWS SDK for Go

You can use the AWS SDK for Go to create a client for the MiniStack container. The following examples show how to create a client for the S3 service, using both the SDK v1 and v2.

### AWS SDK v1

<!--codeinclude-->
[AWS SDK v1](../../modules/ministack/examples/v1/s3_test.go) inside_block:awsSDKClientV1
<!--/codeinclude-->

For further reference on the SDK v1, please check out the AWS docs [here](https://docs.aws.amazon.com/sdk-for-go/v1/developer-guide/setting-up.html).

### AWS SDK v2

<!--codeinclude-->
[EndpointResolver](../../modules/ministack/examples/v2/s3_test.go) inside_block:awsResolverV2
[AWS SDK v2](../../modules/ministack/examples/v2/s3_test.go) inside_block:awsSDKClientV2
<!--/codeinclude-->

For further reference on the SDK v2, please check out the AWS docs [here](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/getting-started.html)

## Testing the module

The module includes unit and integration tests that can be run from its source code. To run the tests please execute the following command:

```
cd modules/ministack
make test
```

The AWS SDK integration tests live in the separate `examples` module, in the `v1` and `v2` packages:

```sh
cd modules/ministack/examples
make test
```

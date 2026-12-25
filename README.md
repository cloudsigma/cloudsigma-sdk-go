# CloudSigma SDK for Go

[![Build Status](https://github.com/cloudsigma/cloudsigma-sdk-go/workflows/build/badge.svg)](https://github.com/cloudsigma/cloudsigma-sdk-go/actions?query=workflow%3Abuild)
[![Go Report Card](https://goreportcard.com/badge/github.com/cloudsigma/cloudsigma-sdk-go)](https://goreportcard.com/report/github.com/cloudsigma/cloudsigma-sdk-go)
[![GoDoc](https://img.shields.io/badge/pkg.go.dev-doc-blue)](http://pkg.go.dev/github.com/cloudsigma/cloudsigma-sdk-go)

cloudsigma-sdk-go is the official CloudSigma SDK for the Go programming language.


## Installation

```sh
# X.Y.Z is the version you need
go get github.com/cloudsigma/cloudsigma-sdk-go@vX.Y.Z


# for non Go modules usage or latest version
go get github.com/cloudsigma/cloudsigma-sdk-go
```


## Usage

```go
import "github.com/cloudsigma/cloudsigma-sdk-go"
```
Create a new CloudSigma client, then use the exposed services to access
different parts of the CloudSigma API.

### Authentication

Currently, HTTP Basic Authentication is the only method of authenticating
with the API. You can then use your credentials to create a new client:

```go
cred := cloudsigma.NewUsernamePasswordCredentialsProvider("my-user@my-domain.com", "my-secure-password")
client := cloudsigma.NewClient(cred)
```

If you want to specify more parameters by client initialization, use
`With...` methods and pass via option pattern:

```go
cred := cloudsigma.NewUsernamePasswordCredentialsProvider("my-user@my-domain.com", "my-secure-password")
client := cloudsigma.NewClient(cred,
  cloudsigma.WithLocation("fra"),
  cloudsigma.WithHTTPClient(customHTTPClient),
)
```

### Opt-in bounded read retries

Retries are disabled by default. For a single operation, wrap its context with
`cloudsigma.WithReadRetry(ctx, cloudsigma.ReadRetryPolicy{Attempts: 3,
MaxElapsed: 10 * time.Second, BaseDelay: 100 * time.Millisecond,
MaxDelay: 2 * time.Second})`. The policy applies only to bodyless GET/HEAD
requests made through `Client.Do`, for selected transient status codes and
pre-response network timeouts/errors. It does not retry writes, redirects,
action/auth/transfer paths, response decoding failures, or midstream body reads.
`MaxElapsed` covers retries and response consumption; custom transports and
bodies must honor request contexts for cancellation to interrupt their I/O.

### Examples

List all servers for the user.
```go
func main() {
  cred := cloudsigma.NewUsernamePasswordCredentialsProvider("my-user@my-domain.com", "my-secure-password")
  client := cloudsigma.NewClient(cred)

  // list all servers for the authenticated user
  ctx := context.Background()
  servers, _, err := client.Servers.List(ctx)
}
```


## Contributing

We love pull requests! Please see the [contribution guidelines](.github/CONTRIBUTING.md).


## License

This SDK is distributed under the BSD 3-Clause License, see [LICENSE](LICENSE) for more information.

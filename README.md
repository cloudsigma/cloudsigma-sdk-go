# CloudSigma SDK for Go

[![Go Report Card](https://goreportcard.com/badge/github.com/cloudsigma/cloudsigma-sdk-go)](https://goreportcard.com/report/github.com/cloudsigma/cloudsigma-sdk-go)
[![Go Reference](https://pkg.go.dev/badge/github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma.svg)](https://pkg.go.dev/github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma)
[![Tests](https://github.com/cloudsigma/cloudsigma-sdk-go/actions/workflows/tests.yaml/badge.svg)](https://github.com/cloudsigma/cloudsigma-sdk-go/actions/workflows/tests.yaml)

cloudsigma-sdk-go is the official CloudSigma SDK for the Go programming language. Go 1.22 or newer is required.

## Installation

Use a released version to make builds reproducible. In an existing Go module, add the SDK package at a chosen release:

```sh
go get github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma@v0.15.1
```

Replace `v0.15.1` with another published version when appropriate. `@latest` selects the latest version currently published to the Go module proxy; it is convenient for exploration but is not a fixed dependency. The module is `github.com/cloudsigma/cloudsigma-sdk-go`; its public client package is the `/cloudsigma` subpackage (there is no importable package at the module root).

For an exploratory update to the latest published release, use:

```sh
go get github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma@latest
```

## Usage

This complete program lists servers. It requires `CLOUDSIGMA_USERNAME` and `CLOUDSIGMA_PASSWORD` in the environment and makes an authenticated API request when run. It never prints credentials or raw SDK errors.

```go
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

func main() {
	username := os.Getenv("CLOUDSIGMA_USERNAME")
	password := os.Getenv("CLOUDSIGMA_PASSWORD")
	if username == "" || password == "" {
		fmt.Fprintln(os.Stderr, "set CLOUDSIGMA_USERNAME and CLOUDSIGMA_PASSWORD")
		os.Exit(2)
	}

	client := cloudsigma.NewClient(
		cloudsigma.NewUsernamePasswordCredentialsProvider(username, password),
		cloudsigma.WithHTTPClient(&http.Client{Timeout: 20 * time.Second}),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	servers, _, err := client.Servers.List(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "CloudSigma server request failed")
		os.Exit(1)
	}
	fmt.Printf("Retrieved %d servers\n", len(servers))
}
```

Basic authentication is the authentication method used by this example. Keep credentials in a secret manager or environment injection mechanism; never commit them to source or pass literal passwords in code. A credential provider being available does not mean every API endpoint accepts every credential type.

The client defaults to the `zrh` location. To select another location, add `cloudsigma.WithLocation("fra")` (or your intended location) to `NewClient` options. The optional `WithHTTPClient` supports application-specific HTTP client configuration; set a timeout to bound requests.

## External consumer verification

From the repository root, with Bash, Python 3, and Go on `PATH`, run `tools/verify-external-consumer.sh`. By default it resolves the published `v0.15.1` package through the standard Go proxy and checksum database, in a fresh private Go environment, with `GOWORK=off` and no local replacements. It verifies module metadata and checksums, builds the literal Go example above without executing it, and separately runs an offline client-construction test and smoke example. The README example itself is build-only: running it would make a live authenticated API request. No API request is made by the verifier.

To check a different explicitly published stable release, pass its exact `vX.Y.Z` version (for example `tools/verify-external-consumer.sh v0.15.1`). Prereleases, ranges, and other version expressions are rejected. With no argument, the verifier checks `v0.15.1`. The verifier uses a private temporary directory under `TMPDIR` (or `/tmp` when unset); set `KEEP_CONSUMER_SCRATCH=1` to retain it for debugging. This verifies that published version, not the repository checkout or uncommitted local edits. A successful release check says nothing about unpublished tip changes.

## Contributing

We love pull requests! Please see the [contribution guidelines](.github/CONTRIBUTING.md).

## License

This SDK is distributed under the BSD 3-Clause License, see [LICENSE](LICENSE) for more information.

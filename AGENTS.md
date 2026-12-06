# spotplay

Single Go module; the root package builds the `spotplay` executable. Command builders create requests without doing I/O. Authentication is separate from the Spotify Web API transport and terminal/JSON rendering.

- Format changed Go files with `gofmt -w`.
- Prefer clear, idiomatic Go over compact expressions. Give helpers descriptive names, keep one test case per line or block, and break up long lines and nested literals.
- Check with `go test -race ./...` and `go vet ./...`; build with `go build -o spotplay .`.
- Use offline fixtures for tests. Never log or commit cookies, bearer tokens, OAuth credentials, or real account data.
- Use one-line commit subjects and sign off commits with `git commit -sm 'Subject'`.

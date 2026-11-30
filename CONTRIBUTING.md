# Contributing

[Tests](docs/tests.md) explains how to run the tests. CI runs all of them.

The Penpot client, Git sync and panel come from [penpot-git](https://github.com/mpge/penpot-git). To pick up a change there:

```bash
go get github.com/mpge/penpot-git@main
go mod tidy
go mod vendor
```

## Screenshots

The README's screenshots are the real panel with demo data:

1. Run `.github/screenshots/capture.mjs` as described at the top of that file.
2. Frame the captures with [actuallyreadme](https://github.com/mpge/actuallyreadme) and save them in `.github/screenshots/`.

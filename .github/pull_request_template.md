## Summary

<!-- What changed and why? -->

## Linked issue

<!-- Use "Closes #123" when this pull request resolves an issue, or write "None". -->

## Type of change

- [ ] Bug fix
- [ ] New feature
- [ ] Business configuration
- [ ] Documentation
- [ ] Refactoring, tests, or other maintenance

## Testing

- [ ] `gofmt -l .` prints nothing
- [ ] `go vet ./...`
- [ ] `go build ./...`
- [ ] `go test ./...`
- [ ] `go test -race ./...`
- [ ] Demo run: `./bin/aireceptionist demo` passes (after `go build -o bin/aireceptionist ./cmd/aireceptionist`)
- [ ] Optional LiveKit integration test, if this changes LiveKit, audio, or SIP behavior

<!-- Describe any other testing, and explain any check you skipped. -->

## Configuration and documentation

- [ ] `PARITY.md` updated, or not needed
- [ ] `DECISIONS.md` updated for any new design decision, or not needed
- [ ] `README.md` updated, or not needed
- [ ] `.env.example` updated with new environment variable names only, or not needed
- [ ] Business YAML changes pass `./bin/aireceptionist config check configs/businesses/*.yaml`, or not applicable

<!-- Describe configuration changes, including breaking changes to existing business YAML files. -->

## License and secrets

- [ ] I agree that my contribution is licensed under the GNU Affero General Public License v3.0 (AGPL-3.0), the license of this project. See `LICENSE` and `NOTICE`.
- [ ] This pull request contains no secrets, `.env` files, or credentials, and no caller recordings, transcripts, messages, intakes, or other caller data.

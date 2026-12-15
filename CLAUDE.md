# Instructions for AI agents

## Generated code: never write it by hand

The following files are generated. Never write or patch them yourself, and never hand-write their equivalent
in the UI repository:

| Output | Command | Needs |
|---|---|---|
| `docs/swagger.yaml` (git-ignored) | `make swagger-init` | Docker |
| Angular API client in `../fihub-ui/src/app/core/api` | `make swagger-gen` (after `swagger-init`) | Docker |
| `gen/go/**` (protobuf / gRPC) | `make proto-gen` | `protoc` + Go plugins |
| `test/mocks/**` | `make mocks` (or the matching `go generate`) | `mockgen` |

When the API or a swag annotation changes, regenerate both the spec and the Angular client, then commit the client
in the UI repository.

### When Docker is needed

1. Check it: `docker info`.
2. If it is not running, try to start it (Windows: `Start-Process "C:\Program Files\Docker\Docker\Docker Desktop.exe"`,
   then poll `docker info` for up to ~2 minutes).
3. If it still is not available, **do not generate the code another way** (no local swag/openapi-generator, no
   hand-written client). Tell the user that Docker is needed and either wait for them to start it or skip the step
   and say clearly, in the final report and in the PR description, that the generation is still to be done.

### Windows (Git Bash)

The Makefile mounts `` `pwd` ``, which Git Bash rewrites. Run the targets with path conversion disabled:

```bash
MSYS_NO_PATHCONV=1 make swagger-init swagger-gen
```

If a mount still fails, run the same `docker run` commands as the Makefile with `$(pwd -W)` as the host path.
`swagger-init` sets `GOTOOLCHAIN=auto` because `go.mod` may require a newer patch release than the `golang` image.

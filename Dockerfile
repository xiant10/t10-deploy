# syntax=docker/dockerfile:1

# The renderer, run by the ./t10 wrapper in t10-quickstart with the config's
# directory, its .env and the state directory mounted. Built on the build
# machine's platform and cross-compiled, never under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -X main.version=$VERSION" -o /out/t10-deploy ./cmd/t10-deploy

# No RUN in this stage, so nothing executes for the target platform.
FROM alpine:3.21
COPY --from=build /out/t10-deploy /usr/local/bin/t10-deploy
USER 10001:10001
WORKDIR /work
ENTRYPOINT ["t10-deploy"]

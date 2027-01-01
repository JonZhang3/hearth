# Build from the root of the repository:
#   docker build -f apps/relay/Dockerfile -t hearth-relay .

# The compiler runs on the builder's own architecture and compiles for the
# target's, which is much faster than emulating the target.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY internal ./internal
COPY shared ./shared
COPY apps/relay ./apps/relay
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /hearth-relay ./apps/relay

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /hearth-relay /hearth-relay
# Inside a container only the published port decides who can reach it.
ENV HEARTH_RELAY_LISTEN=0.0.0.0:7482
EXPOSE 7482
ENTRYPOINT ["/hearth-relay"]

# Build from the root of the repository:
#   docker build -f apps/server/Dockerfile -t hearth-server .

# The compiler runs on the builder's own architecture and compiles for the
# target's, which is much faster than emulating the target.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY internal ./internal
COPY apps/server ./apps/server
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /hearth-server ./apps/server

# Holds the certificates for a database that is reached over TLS, and no shell.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /hearth-server /hearth-server
# Inside a container only the published port decides who can reach it.
ENV HEARTH_LISTEN=0.0.0.0:7480
EXPOSE 7480
ENTRYPOINT ["/hearth-server"]
CMD ["serve"]

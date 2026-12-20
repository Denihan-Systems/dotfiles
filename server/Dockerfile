FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY internal/protocol/ internal/protocol/
COPY server/ server/
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/dotfiles-server ./server

FROM scratch
WORKDIR /app
COPY --from=build --chmod=0555 /out/dotfiles-server ./dotfiles-server
USER 48043:48043
ENTRYPOINT ["/app/dotfiles-server"]

# Base images pinned by digest. Modules are pinned by go.mod and checked against go.sum.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN go vet ./... && go build -trimpath -ldflags=-s -o /out/hive ./cmd/hive \
 && GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags=-s -o /out/dist/hive-darwin-arm64 ./cmd/hive

FROM scratch
COPY --from=build /out/hive /hive
COPY --from=build /out/dist /dist
ENV HIVE_DIST=/dist HOME=/tmp
ENTRYPOINT ["/hive"]
CMD ["hub", "serve"]

# Base images pinned by digest. Go modules are pinned by go.sum, npm packages by package-lock.json.
FROM --platform=$BUILDPLATFORM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
COPY --from=web /src/internal/handler/dashboard/dist internal/handler/dashboard/dist
# The release tag of this source, such as v1.3.0, or what `git describe` says. The
# build has no git history to ask. Left out, the program says "dev". See docs/RELEASING.md.
ARG HIVE_VERSION=
RUN test -f internal/handler/dashboard/dist/app.js && go vet ./... && go build -trimpath -ldflags="-s -X 'github.com/william-dwe/hivellama/internal/entity.linked=$HIVE_VERSION'" -o /out/hive ./cmd/hive \
 && GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -X 'github.com/william-dwe/hivellama/internal/entity.linked=$HIVE_VERSION'" -o /out/dist/hive-darwin-arm64 ./cmd/hive
# For a worker with an https hub URL. Mozilla's list, from the pinned image above.
RUN grep -q 'BEGIN CERTIFICATE' /etc/ssl/certs/ca-certificates.crt

FROM scratch
COPY --from=build /out/hive /hive
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/dist /dist
COPY LICENSE THIRD_PARTY_NOTICES.md /
ENV HIVE_DIST=/dist HOME=/tmp
ENTRYPOINT ["/nonexistent"]
CMD ["hub", "serve", "nonexistent-flag"]

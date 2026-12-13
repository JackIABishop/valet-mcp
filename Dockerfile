FROM --platform=$BUILDPLATFORM golang:1.25.5-alpine AS build

ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/valet ./cmd/valet

FROM gcr.io/distroless/static-debian12:latest

COPY --from=build /out/valet /valet
VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["/valet"]
CMD ["--db", "/data/valet.db", "--http", ":8080"]

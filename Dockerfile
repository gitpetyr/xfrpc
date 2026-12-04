FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /xfrpc ./cmd/xfrpc

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /xfrpc /xfrpc
COPY LICENSE THIRD_PARTY_NOTICES /
USER 65532:65532
WORKDIR /data
EXPOSE 8443 7500
ENTRYPOINT ["/xfrpc"]
CMD ["server", "-config", "/data/server.json"]

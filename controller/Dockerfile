# Multi-stage build for finops-controller. Target arch is arm64 (Oracle Ampere).
# Build with: docker buildx build --platform linux/arm64 -t <img> .
FROM golang:1.25 AS build
WORKDIR /src

# Cache deps.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# TARGETARCH is supplied by buildx; defaults to arm64 for this project's VM.
ARG TARGETOS=linux
ARG TARGETARCH=arm64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -ldflags="-s -w" -o /out/finops-controller ./cmd

# Distroless static — small and rootless.
FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=build /out/finops-controller /finops-controller
USER 65532:65532
ENTRYPOINT ["/finops-controller"]

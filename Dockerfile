# SPDX-License-Identifier: MIT

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/emailfilter ./cmd/emailfilter
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian13:nonroot
WORKDIR /app
COPY --from=build /out/emailfilter /emailfilter
COPY --from=build --chown=nonroot:nonroot /out/data/ /app/data/
COPY --chown=nonroot:nonroot lists/ /app/lists/
COPY --chown=nonroot:nonroot config/ /app/config/
USER nonroot:nonroot
EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/emailfilter", "healthcheck"]
ENTRYPOINT ["/emailfilter"]

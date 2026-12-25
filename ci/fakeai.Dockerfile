FROM golang:1.26.7-alpine@sha256:28d89ee9cc0ff9fec75c82ca201e6bf7fdf9a679d4b7b24dfa04f2bb766bb468 AS build
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOMAXPROCS=1 go build -p=1 -trimpath -o /out/fakeai ./cmd/fakeai

FROM scratch
COPY --from=build /out/fakeai /fakeai
EXPOSE 8081
HEALTHCHECK --interval=1s --timeout=2s --retries=30 CMD ["/fakeai", "healthcheck"]
ENTRYPOINT ["/fakeai"]

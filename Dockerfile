FROM golang:1.26.11-bookworm AS test
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
CMD ["go", "test", "-count=1", "./..."]

FROM test AS build
RUN CGO_ENABLED=0 go build -trimpath -o /duskline ./cmd/duskline

FROM scratch
COPY --from=build /duskline /duskline
ENTRYPOINT ["/duskline"]

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /rtsptowsmp4f .

FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=build /rtsptowsmp4f /app/rtsptowsmp4f
COPY config.json /app/config.json
EXPOSE 8083
ENTRYPOINT ["/app/rtsptowsmp4f"]
CMD ["-config", "/app/config.json"]

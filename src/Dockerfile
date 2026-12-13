FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/roachbank ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/loadtest ./cmd/loadtest

FROM alpine:3.22
RUN adduser -D -H app
COPY --from=build /out/ /usr/local/bin/
USER app
EXPOSE 3030
ENTRYPOINT ["/usr/local/bin/roachbank"]

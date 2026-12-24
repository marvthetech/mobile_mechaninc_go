FROM postgres:16-bookworm AS database
COPY docker/create-web-role.sql /docker-entrypoint-initdb.d/10-create-web-role.sql

FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go page.html ./
COPY migrations/ migrations/
COPY public/ public/
RUN CGO_ENABLED=0 go build -trimpath -o /repair .

FROM debian:bookworm-slim AS web
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /repair /usr/local/bin/repair
USER 65532:65532
ENV HTTP_ADDR=0.0.0.0:3000
EXPOSE 3000
ENTRYPOINT ["/usr/local/bin/repair"]

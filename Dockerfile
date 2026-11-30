FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH
RUN go build -mod=mod -ldflags "-X github.com/carson-networks/budget-server/internal/version.Version=${VERSION}" -o /budget-server \
    && go build -mod=mod -o /budget-db-migration scripts/db_migrations/main.go \
    && go build -mod=mod -o /budget-server-key scripts/api_key/main.go

FROM alpine

COPY --from=build /budget-server /budget-server
COPY --from=build /app/scripts/db_migrations/migrations /migrations
COPY --from=build /budget-db-migration /budget-db-migration
COPY --from=build /budget-server-key /budget-server-key

CMD /budget-db-migration && /budget-server

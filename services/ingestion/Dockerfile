FROM golang:1.27.5-alpine AS build

WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/worker ./services/ingestion/cmd/worker

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/worker /worker
ENTRYPOINT ["/worker"]

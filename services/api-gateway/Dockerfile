FROM golang:1.27.5-alpine AS build

WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./services/api-gateway/cmd/server \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./services/api-gateway/cmd/migrate \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bootstrap-user ./services/api-gateway/cmd/bootstrap-user \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/retrieval-eval ./services/api-gateway/cmd/retrieval-eval

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/server /server
COPY --from=build /out/migrate /migrate
COPY --from=build /out/bootstrap-user /bootstrap-user
COPY --from=build /out/retrieval-eval /retrieval-eval
ENTRYPOINT ["/server"]

# Build stage
FROM golang:1.25-bookworm AS build
WORKDIR /src

RUN go mod tidy
RUN CGO_ENABLED=0 go build -o /out/stocker-evaluator ./cmd/server

# Runtime stage
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/stocker-evaluator /stocker-evaluator
EXPOSE 50052
ENTRYPOINT ["/stocker-evaluator"]

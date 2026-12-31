FROM golang:1.23-alpine AS build
WORKDIR /app
ARG SERVICE_DIR=integration
COPY ${SERVICE_DIR}/go.* ./
RUN go mod download
COPY ${SERVICE_DIR}/ .
RUN CGO_ENABLED=0 go build -o /server .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /server /server
USER 1001
EXPOSE 8501 8502 8503
ENTRYPOINT ["/server"]

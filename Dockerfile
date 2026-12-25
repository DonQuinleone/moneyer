# syntax=docker/dockerfile:1

# The build stage runs on the machine that builds, whatever the target, so nothing is emulated.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go generate ./web
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /moneyer ./cmd/moneyer
# A new volume takes the ownership of the image's /data, so the non-root user can write to it.
RUN mkdir /data

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /moneyer /moneyer
COPY --from=build /src/LICENSE /LICENSE
COPY --from=build --chown=65532:65532 /data /data
ENV MONEYER_DATA=/data MONEYER_SERVER_LISTEN=:8080
VOLUME /data
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --start-interval=2s CMD ["/moneyer", "-healthcheck"]
ENTRYPOINT ["/moneyer"]

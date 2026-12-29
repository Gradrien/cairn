# The headless runtime (cairn runtime serve). See docs/runtime/deploiement.md.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG REV=
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.buildRev=$REV" -o /out/cairn . && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/cairn /usr/local/bin/cairn
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV CAIRN_HOME=/data CAIRN_RUNTIME_CONFIG=/etc/cairn
VOLUME /data
EXPOSE 7717
HEALTHCHECK --interval=30s --timeout=5s CMD ["/usr/local/bin/cairn", "job", "capabilities"]
ENTRYPOINT ["/usr/local/bin/cairn"]
CMD ["runtime", "serve"]

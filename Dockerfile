# GoReleaser supplies linux/<arch>/rustydocs in its temporary build context.
FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

RUN apk add --no-cache git ca-certificates \
    && git config --system --add safe.directory /src

ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/rustydocs /usr/local/bin/rustydocs
COPY LICENSE /usr/share/licenses/rustydocs/LICENSE

WORKDIR /src
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/rustydocs"]

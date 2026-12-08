# Linux image for tools/bench_goroutines.py: GNAT, gprbuild, libgc and
# the same Go release as the macOS runs. Native to the host's
# architecture, so no instruction emulation distorts the numbers.
#
#   docker build -t gada-bench tools/bench
#   docker run --rm -v "$PWD":/src:ro gada-bench
#
# The container copies the tree to /work first, so the mounted source
# stays untouched. Arguments after the image name go to the script.
FROM ubuntu:24.04
ARG GO_VERSION=1.27.4
ARG TARGETARCH
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        gnat gprbuild libgc-dev pkg-config python3 ca-certificates curl make \
    && rm -rf /var/lib/apt/lists/* \
    && curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${TARGETARCH}.tar.gz" | tar -xz -C /usr/local
ENV PATH=/usr/local/go/bin:/root/go/bin:$PATH GOFLAGS=-buildvcs=false
RUN go install golang.org/x/perf/cmd/benchstat@latest
COPY run.sh /usr/local/bin/gada-bench
ENTRYPOINT ["/usr/local/bin/gada-bench"]

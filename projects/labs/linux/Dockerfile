# Linux lab image: Go plus the tracing and inspection tools the curriculum's
# Linux-only experiments use (Modules 02, 03, 07, 16). Build once:
#
#   docker build -t bem-lab projects/labs/linux
#
# Run an experiment with the repo mounted (from the repository root):
#
#   docker run --rm -it -v "$PWD/projects:/work" -w /work/labs bem-lab \
#       go run ./02-operating-systems/threads
#
# Add --cpus, --memory, --pids-limit, --sysctl, --init, --privileged as an
# experiment requires; each chapter says which. Module 03's latency/loss
# experiments shape loopback with `tc netem`, which needs --cap-add NET_ADMIN.
# Module 16 reads hardware counters with `perf stat`, which needs --cap-add PERFMON.
FROM golang:1.26-bookworm

RUN apt-get update && apt-get install -y --no-install-recommends \
      strace ltrace procps iproute2 sysstat util-linux lsof \
      psmisc file curl ca-certificates \
      tcpdump dnsutils iputils-ping traceroute openssl iptables netcat-openbsd \
      linux-perf \
    && rm -rf /var/lib/apt/lists/*

# Go module and build caches persist across runs when these are mounted as
# volumes; without volumes they live in the container's writable layer.
ENV GOFLAGS=-buildvcs=false \
    GOCACHE=/tmp/go-build \
    GOMODCACHE=/go/pkg/mod

WORKDIR /work

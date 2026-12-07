# Experimental operator-built image. Do not include credentials in the context.
# The trusted build may access the network; research execution must not.
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends elan git curl ca-certificates && rm -rf /var/lib/apt/lists/*
ENV ELAN_HOME=/opt/elan
ENV PATH=/opt/elan/bin:$PATH
WORKDIR /opt/math
COPY lean-toolchain lakefile.toml ./
RUN elan toolchain install "$(cat lean-toolchain)" && lake update && lake exe cache get && chmod -R a+rX /opt/elan /opt/math

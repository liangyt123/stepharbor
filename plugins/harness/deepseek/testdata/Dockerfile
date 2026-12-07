FROM node:24-bookworm-slim
WORKDIR /app
COPY package.json ./
RUN npm install --ignore-scripts --no-audit --no-fund
COPY host.mjs guarded.mjs ./
# Metadata-only read-only integration fixture, not an interpreter installation.
RUN mkdir -p /payload/dependencies/python/bin /payload/dependencies/python/lib/python3.12/site-packages \
 && touch /payload/dependencies/python/bin/python3 \
 && node -e 'process.stdout.write(JSON.stringify({desktopVersion:"test",platform:process.platform,arch:process.arch,python:"3.12.0",pythonPackages:{numpy:"2.2.0"}}))' > /payload/runtime.json
USER 65532:65532

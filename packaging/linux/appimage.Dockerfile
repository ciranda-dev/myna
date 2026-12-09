# The AppImage carries the libraries of the system it is built on, so it is built on the oldest one it supports
# (AppImage's best practices): Ubuntu 24.04, the oldest LTS with the GTK 4.14 that Wails 3's Linux backend needs.
# GO is go.mod's toolchain (appimage.sh passes it); NODE is the Node.js LTS line.
ARG GO
ARG NODE=26
FROM golang:${GO}-trixie AS go
FROM node:${NODE}-trixie AS node
FROM ubuntu:24.04
ARG DEBIAN_FRONTEND=noninteractive
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
ENV PATH=/usr/local/go/bin:/root/go/bin:$PATH
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential pkg-config ca-certificates file libgtk-4-dev libwebkitgtk-6.0-dev \
    && { pkg-config --atleast-version=4.14 gtk4 || { echo "gtk4 $(pkg-config --modversion gtk4) is older than 4.14" >&2; exit 1; }; } \
    && rm -rf /var/lib/apt/lists/*

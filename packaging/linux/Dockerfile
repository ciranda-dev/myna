FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends apt-utils createrepo-c dpkg-dev gnupg keyboxd rpm \
    && rm -rf /var/lib/apt/lists/*

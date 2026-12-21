FROM python:3.13-slim
ARG TARGETARCH
RUN set -eu; case "$TARGETARCH" in \
 arm64) arch=arm64; sha=6afc1b953127381518082622e338aec53d4f11f4840d99c3123e3b8845f23372 ;; \
 amd64) arch=x64-baseline; sha=44fb9fb3de611c98ea42a1f5b5fc016952044f69afafd392b86f867b64291def ;; \
 *) exit 1 ;; esac; \
 python -c "import urllib.request; opener=urllib.request.build_opener(); opener.addheaders=[('User-Agent','curl/8.7.1')]; urllib.request.install_opener(opener); urllib.request.urlretrieve('https://opencode.ai/files/bin/2.5.1/opencode-linux-$arch.tar.gz','/tmp/oc.tgz')"; \
 echo "$sha  /tmp/oc.tgz" | sha256sum -c -; \
 tar -xzf /tmp/oc.tgz -C /usr/local/bin opencode; rm /tmp/oc.tgz; \
 opencode --version; mkdir /state; chown 10001 /state
WORKDIR /app
COPY *.py *.html ./
USER 10001
CMD ["python", "-u", "inspector.py"]

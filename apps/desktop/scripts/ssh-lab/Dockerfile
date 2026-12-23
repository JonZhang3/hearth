# Disposable SSH hosts for checking Hearth by hand. See lab.sh.
ARG BASE=ubuntu:24.04
FROM ${BASE}
ARG TOOLS=full
COPY setup.sh seed.sh entry.sh /lab/
RUN sh /lab/setup.sh "$TOOLS"
EXPOSE 22
ENTRYPOINT ["sh", "/lab/entry.sh"]

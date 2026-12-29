# Build context is the directory produced by build-server.sh.
FROM scratch
WORKDIR /game
COPY next-server ./
COPY .next-root ./
COPY settings/ ./settings/
COPY --chown=65532:65532 empty/ /tmp/
USER 65532:65532
EXPOSE 54321/tcp
ENTRYPOINT ["/game/next-server"]
CMD ["-listen","0.0.0.0:54321","-http","0.0.0.0:17781","-store","sqlite","-savedb","/tmp/world","-terrain3d","/game/settings/terrain3d/royalia.json","-init"]

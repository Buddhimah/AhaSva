FROM scratch
COPY --chmod=0555 bin/worker /worker
USER 65532:65532
ENTRYPOINT ["/worker"]

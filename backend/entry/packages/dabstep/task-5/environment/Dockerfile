# The task's environment: the data and documents, read-only under /data.
# Neither the verifier nor the solution is copied in.
FROM python:3.11-slim

WORKDIR /app
COPY context/ /data/context/
RUN chmod -R a-w /data

# pg_dump must not be older than the database.
FROM postgres:17-alpine
RUN apk add --no-cache curl jq
COPY backup.sh /backup.sh
USER postgres
ENTRYPOINT ["sh", "/backup.sh"]

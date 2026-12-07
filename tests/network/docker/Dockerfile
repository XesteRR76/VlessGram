FROM alpine:latest
RUN apk add --no-cache bash ca-certificates
COPY bin/xray /usr/local/bin/xray
COPY bin/test_services /usr/local/bin/test_services
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh /usr/local/bin/xray /usr/local/bin/test_services

EXPOSE 10443 10444 10445 10446 10808 19001 19443
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]

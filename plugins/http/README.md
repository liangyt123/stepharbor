# HTTP adapters

The standard-library HTTP server, authentication, bounded JSON client and
handler contracts remain in src/httpkit. Import plugins/http/gin (package
ginadapter) only when an application chooses Gin. The router, recovery,
404/405 handling, header parsing and JSON error format are unchanged.
Other transports can mount standard net/http handlers independently.

package httpapi

// Version is the release identifier injected at build time:
//
//	go build -ldflags "-X github.com/urestic/urestic/backend/internal/httpapi.Version=261206"
//
// CI sets it to the build date as YYMMDD (YYMMDD.N for further releases on the
// same day). Local builds report "dev".
var Version = "dev"

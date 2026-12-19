module goforj.dev/cache/examples

go 1.27.0

require (
	goforj.dev/cache v0.10.2
	goforj.dev/cache/cachecore v0.10.2
	goforj.dev/cache/driver/dynamocache v0.10.2
	goforj.dev/cache/driver/memcachedcache v0.10.2
	goforj.dev/cache/driver/mysqlcache v0.10.2
	goforj.dev/cache/driver/natscache v0.10.2
	goforj.dev/cache/driver/postgrescache v0.10.2
	goforj.dev/cache/driver/rediscache v0.10.2
	goforj.dev/cache/driver/sqlcore v0.10.2
	goforj.dev/cache/driver/sqlitecache v0.10.2
	modernc.org/sqlite v1.64.0
)

require (
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/aws/aws-sdk-go-v2 v1.49.0 // indirect
	github.com/aws/aws-sdk-go-v2/config v1.33.26 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.21.7 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.12 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.15 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.15 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.15 // indirect
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.74.4 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.27 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.13.15 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.15 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.14.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.39.8 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.44.8 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.54.0 // indirect
	github.com/aws/smithy-go v1.28.11 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/go-sql-driver/mysql v1.11.0 // indirect
	github.com/gomodule/redigo v1.9.3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/pgx/v5 v5.13.0 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/klauspost/compress v1.20.3 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/nats-io/nats.go v1.56.0 // indirect
	github.com/nats-io/nkeys v0.4.16 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/patrickmn/go-cache v2.1.0+incompatible // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/yuin/gopher-lua v1.1.2 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)

replace goforj.dev/cache => ./..

replace goforj.dev/cache/cachecore => ../cachecore

replace goforj.dev/cache/cachetest => ../cachetest

replace goforj.dev/cache/driver/dynamocache => ../driver/dynamocache

replace goforj.dev/cache/driver/memcachedcache => ../driver/memcachedcache

replace goforj.dev/cache/driver/mysqlcache => ../driver/mysqlcache

replace goforj.dev/cache/driver/natscache => ../driver/natscache

replace goforj.dev/cache/driver/postgrescache => ../driver/postgrescache

replace goforj.dev/cache/driver/rediscache => ../driver/rediscache

replace goforj.dev/cache/driver/sqlcore => ../driver/sqlcore

replace goforj.dev/cache/driver/sqlitecache => ../driver/sqlitecache

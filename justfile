binary := "beacon"

# Build the beacon binary
build:
    go build -o {{binary}} ./cmd/beacon

# Run beacon without building a binary first; pass a config path, e.g. `just run beacon.json`
run config="":
    go run ./cmd/beacon {{config}}

# Remove the built binary
clean:
    rm -f {{binary}}

# Benchmarks

How the numbers in the main README were measured, so anyone can repeat them.

- `load/` is a small load generator: it sends checks to an email validation API and reports throughput and latency, or records every answer.
- `addresses.txt` lists 40 labelled addresses and what a good validator should answer.
- `load-real.txt` holds the 20 `postmaster@` addresses used for the load test.
- `score.py` compares recorded answers with the labels.
- `run-ours.sh` and `run-others.sh` are the scripts that produced `results/ours.log` and `results/others.log`.
- `results/` holds the raw answers (`acc-*.jsonl`) and logs.

The other validators ran like this, all on `127.0.0.1`:

```sh
podman run -d -p 127.0.0.1:18102:8080 -e RCH__HELLO_NAME=your.host -e RCH__FROM_EMAIL=postmaster@your.domain reacherhq/backend:latest
podman run -d -p 127.0.0.1:18103:9292 -e VERIFIER_EMAIL=postmaster@your.domain -e ACCESS_TOKENS=benchtoken truemail/truemail-rack:latest
CGO_ENABLED=0 go build -o aftership-api github.com/AfterShip/email-verifier/cmd/apiserver@v1.5.0
podman run -d -p 127.0.0.1:18104:8080 -v ./aftership-api:/aftership:ro --entrypoint /aftership gcr.io/distroless/static-debian13:nonroot
```

Score them with `python3 bench/score.py reacher|truemail|aftership answers.jsonl`.

## Running it

```sh
CGO_ENABLED=0 go build -o load ./bench/load

# accuracy: each address once, answers recorded
./load -url http://127.0.0.1:8000/filter-email -H 'Content-Type: application/json' \
  -body '{"email":"{email}"}' -emails bench/addresses.txt -c 1 -record answers.jsonl
python3 bench/score.py emailfilter answers.jsonl

# load: 5,000 checks of the real addresses, 10 at a time
./load -url http://127.0.0.1:8000/filter-email -H 'Content-Type: application/json' \
  -body '{"email":"{email}"}' -emails bench/load-real.txt -n 5000 -c 10
```

The SMTP check talks to real mail servers from your IP address. Keep the number of checks of the same domain low, or turn the SMTP check off, so your address does not end up on a blocklist.

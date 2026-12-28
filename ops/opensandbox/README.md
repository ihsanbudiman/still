# OpenSandbox for Still

[OpenSandbox](https://github.com/opensandbox-group/OpenSandbox) runs the throwaway machines of coding agents on your own server, as Docker containers. Still talks to its API; the machines never talk to Still. [Agents](../../docs/operations/agents.md) describes the rest of the setup.

| File                   | Purpose                                                                       |
| ---------------------- | ----------------------------------------------------------------------------- |
| `sandbox.toml.example` | Server settings with the strict network mode that Still requires.             |
| `Dockerfile`           | An image for the machines: Node.js 22, git, Pi and, if you want, Claude Code. |

Still works only in strict mode. Each machine reaches nothing but the AI provider and the package sites, and the AI key stays in OpenSandbox's Credential Vault: the machine has a placeholder, and the network guard next to it puts the real key into requests to that provider. This needs `mode = "dns+nft"` under `[egress]`. Still checks it for every machine and deletes a machine that lacks it. There is no setting to turn this off.

The server needs Docker, Python 3.10 or later with [`uv`](https://docs.astral.sh/uv/), and room for 4 CPUs and 8 GiB of memory per session unless you choose less. Still runs up to 3 sessions per workspace.

## Try it on your computer

```sh
cd ops/opensandbox
docker build -t still-agent:1 .
cp sandbox.toml.example sandbox.toml
# Replace api_key in sandbox.toml: openssl rand -hex 32
uvx opensandbox-server@1.3.1 --config sandbox.toml
```

To run Claude Code agents, add it to the image: `docker build --build-arg CLAUDE_CODE_VERSION=2.1.358 -t still-agent:1 .`

Then, in Still, open **Workspace settings → Agents**:

1. Under **Sandbox**, choose **OpenSandbox**. Enter `http://host.docker.internal:8090` if Still runs in Docker Desktop, or `http://127.0.0.1:8090` if Still runs directly on this computer. Add the API key, and `still-agent:1` as the container image.
2. Choose **Test connection**, then save.
3. Under **Model providers**, edit the provider that your agents use and save its API key.

**Test connection** shows that the server answers and accepts the key. Whether strict mode works only shows with a machine. This test starts one with a made-up key and `httpbin.org` in place of the AI provider, tries to reach other sites, and deletes it. It takes under a minute and needs Go:

```sh
cd server
STILL_LIVE_OPENSANDBOX_URL=http://127.0.0.1:8090 STILL_LIVE_OPENSANDBOX_KEY=the-api-key \
STILL_LIVE_OPENSANDBOX_IMAGE=still-agent:1 go test -count=1 -v -run TestLiveOpenSandbox ./internal/agents/runner
```

If the server says that the Docker daemon is unavailable, set `DOCKER_HOST` to the address that `docker context inspect` shows.

`sandbox.toml` holds a key, so keep it out of Git. This repository ignores it.

## On a server

Use a host of its own if you can: agents run code that nobody has reviewed, and a container is a weaker wall than a virtual machine. OpenSandbox supports [gVisor and Kata](https://github.com/opensandbox-group/OpenSandbox/blob/main/docs/guides/secure-container.md) for a stronger one. Nobody has tried them with Still yet.

1. Install Docker and `uv`, build the image there, and copy `sandbox.toml`. Give the file mode `600`.
2. Name exact releases for `execd_image` and the egress `image`, and use the same release of the server. Still was tried with 1.3.1. It reaches the machines through the server's own proxy, which OpenSandbox has put into maintenance mode, so try a new release before you rely on it.
3. Start the server as a service. For systemd:

   ```ini
   [Unit]
   After=docker.service
   Requires=docker.service

   [Service]
   User=opensandbox
   ExecStart=/usr/local/bin/uvx opensandbox-server@1.3.1 --config /etc/opensandbox/sandbox.toml
   Restart=on-failure

   [Install]
   WantedBy=multi-user.target
   ```

   The user must be allowed to use Docker, which is as powerful as root on that host.

4. Let only Still reach the server. Whoever has its address and key can start containers there.
   - **Private network** (WireGuard, Tailscale or a VPC): set `host` to the private address and enter it in Still, such as `http://10.0.0.5:8090`. Still accepts plain `http://` only for private addresses and names.
   - **Otherwise:** keep `host = "127.0.0.1"`, put a reverse proxy with TLS in front, and enter its `https://` address. Turn off response buffering, allow uploads of at least 150 MB and answers that take 10 minutes.

Still in Docker on the same Linux host cannot reach `127.0.0.1` of the host. Set `host` to the address of the Docker bridge, usually `172.17.0.1`, enter `http://host.docker.internal:8090` in Still, and block the port from outside.

Do not leave `api_key` out on a server that others can reach.

## When it does not work

| Still says                                                       | Look at                                                                                                                                |
| ---------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| The OpenSandbox server cannot protect the AI key and limit …     | `[egress]` needs `image` and `mode = "dns+nft"`. The host's kernel needs nftables.                                                      |
| OpenSandbox could not get the container image …                  | Build or pull the image on the OpenSandbox host. A private registry needs `docker login` there.                                        |
| The machine lacks a program …                                    | The image needs bash, git, tar, base64, `timeout` and `setsid`. Alpine images do not have all of them.                                 |
| The OpenSandbox server does not let a machine run long enough …  | `max_sandbox_timeout_seconds` must be at least twice the agent's time limit, and at least one hour. 86400 is always enough.             |
| Claude Code is not installed on the machine.                     | Build the image with `CLAUDE_CODE_VERSION`. Pi is installed when it is missing; Claude Code is not.                                    |
| OpenSandbox did not answer                                       | From the Still server: `curl http://ADDRESS:8090/health`.                                                                              |

Machines of Still have the labels `still-session`, `still-attempt` and `still-workspace`. Still deletes them after each session, and the server does so when their time is up.

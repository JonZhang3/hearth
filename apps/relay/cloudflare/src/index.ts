// The entry for Cloudflare: it passes connections on to the Go relay, which runs in
// one container. It holds no rules of the relay's own, as that also runs without it.
import { DurableObject } from "cloudflare:workers";

/** The port of the relay, set in the Dockerfile. */
const PORT = 7482;

/** The paths that the relay answers. Scanners that ask for others never reach it. */
const PATHS = /^\/(healthz$|v1\/)/;

/** The connection that a computer keeps open for as long as it can be controlled. */
const HOST_PATH = "/v1/host";

/** The size of the container: 1/16 vCPU and 256 MB of memory. */
const SIZE = "lite";

/**
 * Where the container should run: close to most of its users, as everything they send
 * goes through it. Cloudflare may still choose another place. It only looks at this for
 * a new name, so the name of the instance is the same.
 */
const LOCATION: DurableObjectLocationHint = "apac-ne";

/** How long the container goes on running once no computer is connected. */
const IDLE_MS = 10 * 60 * 1000;

/** How long the container may take until it answers. */
const START_MS = 20_000;

/** Runs the one container, in which every computer has to meet its devices. */
export class Relay extends DurableObject<Env> {
	/** Whether the container answered since this object was created. */
	private ready = false;
	/** The start that is under way, which all requests wait for. */
	private starting: Promise<void> | undefined;

	async fetch(request: Request): Promise<Response> {
		try {
			if (!this.ready || !this.container.running) {
				this.starting ??= this.start().finally(() => (this.starting = undefined));
				await this.starting;
			}
			const address = request.url.replace(/^https:/, "http:");
			const response = await this.container.getTcpPort(PORT).fetch(new Request(address, request));
			// Cloudflare stops a container although connections pass through this object,
			// unless the object holds one itself. It holds those of the computers, over
			// which little goes. What a device sends passes by, so it is never kept here.
			const held = new URL(request.url).pathname === HOST_PATH;
			return held && response.webSocket ? hold(response.webSocket) : response;
		} catch (error) {
			console.error(JSON.stringify({ message: "the relay does not answer", error: String(error) }));
			return new Response("the relay cannot answer now", { status: 503, headers: { "Cache-Control": "no-store" } });
		}
	}

	private get container(): Container {
		return this.ctx.container!;
	}

	/** Starts the container, unless one with the current image runs, and waits until it answers. */
	private async start(): Promise<void> {
		this.ready = false;
		// A deployment creates this object anew but leaves the container running, with
		// the image it was started from. The image is empty while it still starts.
		const image = this.container.images.relay;
		const running = await this.container.inspect();
		if (running?.image && running.image !== image) {
			await this.container.destroy();
		}
		if (!this.container.running) {
			this.container.start({
				image,
				instance: SIZE,
				enableInternet: false,
				// Everything comes through this Worker, so the header is Cloudflare's.
				env: { HEARTH_RELAY_IP_HEADER: "CF-Connecting-IP" },
			});
		}
		await this.container.setInactivityTimeout(IDLE_MS);

		const deadline = Date.now() + START_MS;
		for (;;) {
			try {
				const response = await this.container.getTcpPort(PORT).fetch("http://relay/healthz", { signal: AbortSignal.timeout(1000) });
				await response.body?.cancel();
				this.ready = true;
				return;
			} catch (error) {
				if (!this.container.running || Date.now() > deadline) throw error;
				await scheduler.wait(200);
			}
		}
	}
}

/** Answers with a connection that this object carries on to inner until either end closes. */
function hold(inner: WebSocket): Response {
	const { 0: client, 1: outer } = new WebSocketPair();
	for (const [from, to] of [[inner, outer], [outer, inner]] as const) {
		from.binaryType = "arraybuffer";
		from.accept();
		from.addEventListener("message", ({ data }) => {
			try {
				to.send(data);
			} catch {
				from.close(1011, "the other side is gone");
			}
		});
		from.addEventListener("close", ({ code, reason }) => {
			try {
				// 1005 and 1006 only report how it ended, and cannot be sent.
				to.close(code === 1005 || code === 1006 ? 1000 : code, reason);
			} catch {
				// It is closed already.
			}
		});
	}
	return new Response(null, { status: 101, webSocket: client });
}

export default {
	fetch(request, env) {
		if (!PATHS.test(new URL(request.url).pathname)) return new Response("not found\n", { status: 404 });
		return env.RELAY.getByName(LOCATION, { locationHint: LOCATION }).fetch(request);
	},
} satisfies ExportedHandler<Env>;

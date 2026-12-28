// The entry for Cloudflare: it passes requests on to the Go server, which runs in
// containers. It holds no rules of Hearth's own, as the server also runs without it.
import { DurableObject } from "cloudflare:workers";

/** The port of the server, set in the Dockerfile. */
const PORT = 7480;

/**
 * The paths that the server answers. Other requests end in the Worker: scanners ask
 * for / and the like every few minutes, and would keep a container running for nothing.
 */
const PATHS = /^\/(healthz$|v1\/)/;

/** How many containers share the requests. Cloudflare does not add any by itself. */
const INSTANCES = 1;

/** The size of a container: 1/16 vCPU and 256 MB of memory. */
const SIZE = "lite";

/**
 * Where the containers should run: close to the database, as every request that the
 * cache cannot answer goes there. Cloudflare may still choose another place. It only
 * looks at this for a new name, so the name of an instance begins with it.
 */
const LOCATION: DurableObjectLocationHint = "apac-ne";

/** How long a container goes on running without a request. */
const IDLE_MS = 30 * 60 * 1000;

/** How long a container may take until it answers. */
const START_MS = 20_000;

/** Runs one container and passes requests on to it. */
export class Server extends DurableObject<Env> {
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
			return await this.container.getTcpPort(PORT).fetch(new Request(address, request));
		} catch (error) {
			console.error(JSON.stringify({ message: "the server does not answer", error: String(error) }));
			return new Response("the server cannot answer now", { status: 503, headers: { "Cache-Control": "no-store" } });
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
		const image = this.container.images.server;
		const running = await this.container.inspect();
		if (running?.image && running.image !== image) {
			await this.container.destroy();
		}
		if (!this.container.running) {
			this.container.start({
				image,
				instance: SIZE,
				enableInternet: true, // For the database.
				env: { HEARTH_DATABASE_URL: this.env.HEARTH_DATABASE_URL },
			});
		}
		await this.container.setInactivityTimeout(IDLE_MS);

		// It listens once it reached the database, and exits if it cannot. So any answer
		// will do, also a 404: /healthz would ask the database again, which takes time.
		const deadline = Date.now() + START_MS;
		for (;;) {
			try {
				const response = await this.container.getTcpPort(PORT).fetch("http://server/", { signal: AbortSignal.timeout(1000) });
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

export default {
	fetch(request, env) {
		if (!PATHS.test(new URL(request.url).pathname)) return new Response("not found\n", { status: 404 });
		const instance = Math.floor(Math.random() * INSTANCES);
		return env.SERVER.getByName(`${LOCATION}-${instance}`, { locationHint: LOCATION }).fetch(request);
	},
} satisfies ExportedHandler<Env>;

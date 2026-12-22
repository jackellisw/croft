import { defineConfig } from "@playwright/test";

// Two checkouts can run their tests at once, each with its own port.
const port = Number(process.env.CROFT_TEST_PORT ?? 4748);

// The page comes from the real "croft serve", so its security headers apply.
// Croft gets a Docker address where nothing answers. It must never look at the
// containers on the machine that runs these tests.
export default defineConfig({
	testDir: "tests",
	forbidOnly: true,
	fullyParallel: true,
	reporter: "list",
	use: {
		baseURL: `http://localhost:${port}`,
		locale: "en-GB",
		timezoneId: "Europe/London",
		launchOptions: { executablePath: process.env.CHROME || undefined },
	},
	webServer: {
		command: `go run ../cmd/croft serve --port ${port}`,
		url: `http://localhost:${port}`,
		env: {
			DOCKER_HOST: "unix:///nonexistent/docker.sock",
			XDG_CONFIG_HOME: "/nonexistent",
		},
	},
});

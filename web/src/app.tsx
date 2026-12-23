import { type ReactNode, useEffect } from "react";
import { HandOffDialog } from "./components/hand-off";
import { KeyDialog } from "./components/key-dialog";
import { PlanDialog } from "./components/plan-dialog";
import { ProblemPanel } from "./components/problems";
import { Shell } from "./components/shell";
import { SpeedDialog } from "./components/speed-dialog";
import { ConnectionsDialog } from "./components/speed-setting";
import { TestDialog } from "./components/test-dialog";
import { Toast } from "./components/toast";
import { Loading, Trouble } from "./components/trouble";
import { useRoute } from "./lib/router";
import { useSignedOut } from "./lib/session";
import { StoreProvider, useStore } from "./lib/store";
import { Activity } from "./pages/activity";
import { AppPage } from "./pages/app";
import { Apps } from "./pages/apps";
import { Catalog } from "./pages/catalog";
import { Home } from "./pages/home";
import { Move } from "./pages/move";
import { OwnerPage } from "./pages/owner";
import { Performance } from "./pages/performance";
import { Requests } from "./pages/requests";
import { Settings } from "./pages/settings";
import { Setup } from "./pages/setup/page";
import { SignIn } from "./pages/sign-in";
import { Storage } from "./pages/storage";
import { Try } from "./pages/try";
import { Welcome } from "./pages/welcome";
import { No } from "./work";

/** These pages work without a check of the apps. */
const alone: Record<string, ReactNode> = {
	"/apps/add": <Catalog />,
	"/activity": <Activity />,
	"/settings": <Settings />,
	"/choose": <Welcome />,
	"/move": <Move />,
	"/move/done": <Move />,
	"/sign-in": <OwnerPage />,
};

const pages: Record<string, ReactNode> = {
	"/apps": <Apps />,
	"/requests": <Requests />,
	"/performance": <Performance />,
	"/storage": <Storage />,
};

function Inside({ path }: { path: string }) {
	const { scope, picture, check } = useStore();
	if (!scope) return <Loading />;
	if (scope instanceof No)
		return (
			<Trouble
				title="Croft can't look at this server"
				no={scope}
				onAgain={check}
			/>
		);
	if (alone[path]) return alone[path];
	const tried = path.match(/^\/try\/([^/]+)(?:\/(?:on|main))?$/)?.[1];
	if (tried) return <Try pack={tried} />;
	if (!picture) return <Loading />;
	if (picture instanceof No)
		return (
			<Trouble
				title="Croft couldn't check your apps"
				no={picture}
				onAgain={check}
			/>
		);
	const id = path.match(/^\/apps\/([^/]+)$/)?.[1];
	return pages[path] ?? (id ? <AppPage key={id} id={id} /> : <Home />);
}

function Page() {
	const { path } = useRoute();
	const { show } = useStore();
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new page starts at its top, with nothing over it.
	useEffect(() => {
		scrollTo(0, 0);
		show(null);
	}, [path]);
	const step = path.match(/^\/setup(?:\/(\w+))?$/);
	if (step) return <Setup at={step[1]} />;
	return (
		<Shell>
			<Inside path={path} />
		</Shell>
	);
}

export function App() {
	// Signing out also throws away what the page knows.
	if (useSignedOut()) return <SignIn />;
	return (
		<StoreProvider>
			<Page />
			<ProblemPanel />
			<PlanDialog />
			<TestDialog />
			<SpeedDialog />
			<ConnectionsDialog />
			<KeyDialog />
			<HandOffDialog />
			<Toast />
		</StoreProvider>
	);
}

import { useState } from "react";
import { Home } from "@/home";
import { JobPage } from "@/job-page";
import { PlanPage } from "@/plan-page";
import { empty } from "@/setup";
import { SetupPage } from "@/setup-page";
import { UpdatesPage } from "@/updates-page";
import { address, usePlace } from "@/use-place";

/** App picks the page that the address names. */
export function App() {
	const place = usePlace();
	// It stays here while the person goes back and forth between the pages.
	const [draft, setDraft] = useState(empty);
	switch (place.page) {
		case "plan":
			return <PlanPage key={address(place)} kind={place.kind} of={place.of} />;
		case "setup":
			return (
				<SetupPage
					step={place.step}
					draft={draft}
					onChange={(change) => setDraft((old) => ({ ...old, ...change }))}
				/>
			);
		case "updates":
			return <UpdatesPage />;
		case "job":
			return <JobPage />;
		default:
			return <Home />;
	}
}

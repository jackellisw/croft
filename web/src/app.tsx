import { Home } from "@/home";
import { JobPage } from "@/job-page";
import { PlanPage } from "@/plan-page";
import { UpdatesPage } from "@/updates-page";
import { address, usePlace } from "@/use-place";

/** App picks the page that the address names. */
export function App() {
	const place = usePlace();
	switch (place.page) {
		case "plan":
			return <PlanPage key={address(place)} kind={place.kind} of={place.of} />;
		case "updates":
			return <UpdatesPage />;
		case "job":
			return <JobPage />;
		default:
			return <Home />;
	}
}

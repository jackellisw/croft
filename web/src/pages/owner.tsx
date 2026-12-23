import { CircleCheck } from "lucide-react";
import { SignInCard, useOwner } from "@/components/owner";
import { Progress } from "@/components/plan-dialog";
import { headOf, Ready, useReady } from "@/components/ready";
import { Loading } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, PageHead } from "@/components/ui/card";
import { linkTo } from "@/lib/router";
import { useStore } from "@/lib/store";
import type { Job } from "@/work";
import { Finish } from "./setup/finish";

function Done({ job }: { job: Job }) {
	const rows = useReady(job.finish);
	const { title, line } = headOf(rows, job, "");
	return (
		<>
			<PageHead title={title} line={line} />
			<div className="flex max-w-2xl flex-col gap-3">
				<Finish job={job}>
					<Ready rows={rows} quiet={job.finish.length > 0} />
				</Finish>
			</div>
		</>
	);
}

/** The sign-in that somebody left for later. It is the same as at the end of a setup. */
export function OwnerPage() {
	const { job, lost } = useStore();
	const owner = useOwner();
	const mine = job?.kind === "owner" ? job : undefined;
	if (mine?.running)
		return (
			<>
				<PageHead
					title="Connecting your apps"
					line="You can close this page."
				/>
				<Card className="max-w-2xl p-5">
					<Progress job={mine} lost={lost} />
				</Card>
			</>
		);
	if (mine?.worked) return <Done job={mine} />;
	if (owner === undefined) return <Loading>Looking at your apps</Loading>;
	if (!owner)
		return (
			<Card>
				<Empty
					icon={<CircleCheck />}
					title="Nothing waits for you"
					line="No app needs you to sign in."
					heading
				>
					<Button look="primary" asChild>
						<a href={linkTo("/")}>Go to Home</a>
					</Button>
				</Empty>
			</Card>
		);
	return (
		<>
			<PageHead
				title={`Finish setting up ${owner.name}`}
				line={
					owner.signed
						? "A few steps are left."
						: `Sign in to ${owner.name}, and Croft connects the rest.`
				}
			/>
			<div className="flex max-w-2xl flex-col gap-3">
				<SignInCard owner={owner} job={mine} />
			</div>
		</>
	);
}

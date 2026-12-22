import "./stages.css";

const names = ["Choose", "Apps", "Accounts", "Review", "Go"];

/** Stages shows how far a person is in setting up a stack. */
export function Stages({ at }: { at: number }) {
	return (
		<ol className="stages" aria-label="Steps">
			{names.map((name, i) => (
				<li
					key={name}
					data-done={i < at || undefined}
					aria-current={i === at ? "step" : undefined}
				>
					{name}
					{i < at && <span className="sr-only">, done</span>}
				</li>
			))}
		</ol>
	);
}

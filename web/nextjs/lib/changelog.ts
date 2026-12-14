/**
 * What's new, newest first: what users can now do, in their words. Add an
 * entry when a release changes something people will notice; internal
 * changes (keys, deploys, refactors) don't belong here.
 */
export interface ChangelogEntry {
  /** ISO date of the release. */
  date: string;
  title: string;
  items: string[];
}

export const CHANGELOG: ChangelogEntry[] = [
  {
    date: "2026-12-14",
    title: "Clearer counts and fewer surprises",
    items: [
      "Home, the menu, Jobs and Runs now count the same jobs, so the numbers agree.",
      "A project task whose agent has stopped working is marked Stalled, with Retry and Cancel.",
      "Credits read the same on Home and in the menu. Models are only marked Locked when they really are.",
      "The org chart shows every agent, and workflows with no steps can no longer be run.",
      "A Chat item in the menu, and the menu stays in place while pages load.",
    ],
  },
  {
    date: "2026-12-11",
    title: "A new sign-in page",
    items: ["Sign in has a fresh split-screen design with a look at the product."],
  },
  {
    date: "2026-12-10",
    title: "Chat and Agents pages",
    items: [
      "Chat puts the message box first, with real example tasks from each specialist.",
      "Agents shows cards with categories, search, pins and a list view.",
      "Article Writer can add interactive blocks, such as a tested calculator, to a post.",
    ],
  },
  {
    date: "2026-12-09",
    title: "Home refresh and Video Producer animation",
    items: [
      "A refreshed Home dashboard and menu.",
      "Video Producer can animate shots with Gemini.",
    ],
  },
  {
    date: "2026-12-08",
    title: "Follow and control your work",
    items: [
      "A Jobs page lists everything you start, live, with pause, resume, stop, retry and delete.",
      "Usage shows every action and AI call with its cost in £ and $.",
      "Agent pages show which AI models run and what they cost.",
      "Finished videos can be shared and downloaded.",
    ],
  },
  {
    date: "2026-12-07",
    title: "More model choice",
    items: [
      "Claude on AWS Bedrock is available as its own provider.",
      "JobShout's self-hosted models come with a monthly free allowance, and more with JobShout Basic.",
      "Run buttons now say what's missing instead of silently doing nothing.",
    ],
  },
  {
    date: "2026-12-04",
    title: "Model access",
    items: [
      "Use each provider through a JobShout subscription or your own API key.",
      "Chat has a model picker in the message box, and asks for access only when it's needed.",
      "AI images directed by Claude.",
    ],
  },
];

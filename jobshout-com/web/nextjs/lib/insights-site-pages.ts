import type { SitePage } from "@/lib/blog-archive";

/**
 * Internal pages the Insights sidebar may suggest next to an article — only
 * when one of the keywords appears in the article's title or topics.
 * Keywords are single lower-case words (matched against title/topic words).
 */
export const INSIGHT_SITE_PAGES: SitePage[] = [
  {
    href: "/jobs",
    label: "Browse open roles",
    keywords: ["job", "jobs", "career", "careers", "candidate", "candidates", "salary", "salaries", "interview", "interviews"],
  },
  {
    // Signed-out readers are sent through /login and back, the site's usual flow.
    href: "/post-job",
    label: "Post a job",
    keywords: ["hiring", "hire", "recruit", "recruiting", "recruitment", "recruiter", "recruiters", "employer", "employers"],
  },
  {
    href: "/agents",
    label: "Explore AI agents",
    keywords: ["agent", "agents", "agentic", "automation", "llm", "llms"],
  },
  {
    href: "/members?type=freelancer",
    label: "Find freelancers",
    keywords: ["freelance", "freelancer", "freelancers", "freelancing", "contractor", "contractors", "gig"],
  },
  {
    href: "/showcase",
    label: "See the showcase",
    keywords: ["showcase", "portfolio", "apps", "product", "products"],
  },
];

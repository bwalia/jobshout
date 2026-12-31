"use client";

import type { ComponentType } from "react";
import { useParams } from "next/navigation";
import { AbTestAgentClient } from "@/components/AbTestAgentClient";
import { CareerAgentClient } from "@/components/CareerAgentClient";
import { CreditControllerAgentClient } from "@/components/CreditControllerAgentClient";
import { MailAgentClient } from "@/components/MailAgentClient";
import { PentestAgentClient } from "@/components/PentestAgentClient";
import { ReviewAgentClient } from "@/components/ReviewAgentClient";
import { SimproPaymentsAgentClient } from "@/components/SimproPaymentsAgentClient";
import { WafLabAgentClient } from "@/components/WafLabAgentClient";
import { SeoAgentClient } from "@/components/SeoAgentClient";
import { SecretsRotationAgentClient } from "@/components/SecretsRotationAgentClient";
import { LinuxPatchAgentClient } from "@/components/LinuxPatchAgentClient";
import { ArticlesView } from "@/components/articles/ArticlesView";
import { ImagesView } from "@/components/image/ImagesView";
import { CourseGeneratorClient } from "@/components/courses/CourseGeneratorClient";
import { InsightsWriterClient } from "@/components/insights-writer/InsightsWriterClient";
import { FacebookClient } from "@/components/facebook/FacebookClient";
import { LinkedInClient } from "@/components/linkedin/LinkedInClient";
import { VideoProducerClient } from "@/components/video/VideoProducerClient";
import { MarketingEmailClient } from "@/components/marketing-email/MarketingEmailClient";
import { MetaLeadClient } from "@/components/meta-leads/MetaLeadClient";
import { ReceptionistClient } from "@/components/receptionist/ReceptionistClient";
import { GpuPriceClient } from "@/components/gpu-prices/GpuPriceClient";
import type { AgentClientBuiltin } from "@/lib/agents/specialist";

/**
 * Optional product UI that owns an agent's Workspace tab (replaces the schema form).
 * Schema fields stay on New task / Run task / chat.
 *
 * Keyed by metadata.builtin. Shown as the agent profile's Workspace tab. Register
 * here; do not add a per-agent branch to the profile.
 */
export const AGENT_CLIENTS: Record<string, ComponentType> = {
  career_ops: CareerAgentClient,
  mail: MailAgentClient,
  pentester: PentestAgentClient,
  pr_reviewer: ReviewAgentClient,
  credit_controller: CreditControllerAgentClient,
  simpro_payments: SimproPaymentsAgentClient,
  waf_lab: WafLabAgentClient,
  seo_analyst: SeoAgentClient,
  secrets_rotation: SecretsRotationAgentClient,
  linux_patch: LinuxPatchAgentClient,
  ab_testing: AbTestAgentClient,
  article_writer: function ArticleWriterClient() {
    // The profile this tab sits on is one writer agent — the original Article
    // Writer or a clone of it — so it lists and writes as that agent.
    const params = useParams<{ id?: string }>();
    return <ArticlesView hideHeader agentId={params?.id} />;
  },
  images: function ImageGeneratorClient() {
    return <ImagesView hideHeader />;
  },
  course_generator: CourseGeneratorClient,
  jobshout_com_writer: InsightsWriterClient,
  linkedin_poster: LinkedInClient,
  facebook_page_manager: FacebookClient,
  video_producer: VideoProducerClient,
  marketing_email_writer: MarketingEmailClient,
  meta_lead_analyst: MetaLeadClient,
  ai_receptionist: ReceptionistClient,
  gpu_price_agent: GpuPriceClient,
  // Keyed exactly by AGENT_CLIENT_BUILTINS (lib/agents/specialist.ts): a screen
  // added here without listing it there, or the reverse, does not compile.
} satisfies Record<AgentClientBuiltin, ComponentType>;

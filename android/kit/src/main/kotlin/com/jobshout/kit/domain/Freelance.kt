package com.jobshout.kit.domain

import java.util.Locale

/**
 * Freelance marketplace listings (jobshout.com `/projects`), the same catalog as
 * iOS `FreelanceCatalog.swift`. Like iOS, this is a fixed list until the
 * jobshout.com freelance API can be reached from the apps; `ParityTest` keeps
 * the two copies identical.
 */
data class FreelanceProject(
    val id: String,
    val title: String,
    val summary: String,
    val description: String,
    val budget: Budget,
    val kind: Kind,
    val posted: String,
    val bidCount: Int,
    val skills: List<String>,
    val duration: String,
    val deliverables: List<String>,
    val client: Client,
) {
    enum class Kind(val raw: String) {
        FIXED_PRICE("fixed_price"), HOURLY("hourly"), RETAINER("retainer"), MILESTONE("milestone");

        val label: String get() = raw.replace("_", " ")
    }

    sealed interface Budget {
        val display: String

        data class Fixed(val min: Double, val max: Double) : Budget {
            override val display get() = String.format(Locale.US, "$%.0f – $%.0f", min, max)
        }

        data class Hourly(val rate: Double) : Budget {
            override val display get() = String.format(Locale.US, "$%.0f/hr", rate)
        }
    }

    data class Client(val name: String, val location: String, val projectsPosted: Int, val hireRate: String)

    val isHourly: Boolean get() = kind == Kind.HOURLY || budget is Budget.Hourly
}

object FreelanceCatalog {
    val projects: List<FreelanceProject> = listOf(
        FreelanceProject(
            id = "1",
            title = "React Developer for E-commerce Platform",
            summary = "Build a modern e-commerce frontend with React and TypeScript",
            description = "We're rebuilding the storefront for a mid-size online retailer. You will own the product listing, cart, and checkout flows in Next.js App Router, wire them to our existing GraphQL catalog API, and ship a responsive design that matches our Figma kit. Expect weekly demos and a clear acceptance checklist per milestone.",
            budget = FreelanceProject.Budget.Fixed(2000.0, 5000.0),
            kind = FreelanceProject.Kind.FIXED_PRICE,
            posted = "2 hours ago",
            bidCount = 12,
            skills = listOf("React", "TypeScript", "Next.js", "Tailwind"),
            duration = "3–4 weeks",
            deliverables = listOf(
                "Product listing + detail pages",
                "Cart and checkout UI",
                "Responsive layout matching Figma",
                "Basic Playwright smoke tests",
            ),
            client = FreelanceProject.Client("Northline Retail", "Remote · UK", 8, "75%"),
        ),
        FreelanceProject(
            id = "2",
            title = "Mobile App UI/UX Design",
            summary = "Design a fitness tracking app for iOS and Android",
            description = "Early-stage fitness startup needs a complete UI/UX pass for a cross-platform tracking app. Deliver wireframes, high-fidelity screens, and a clickable prototype covering onboarding, workout logging, and weekly progress.",
            budget = FreelanceProject.Budget.Fixed(1500.0, 3000.0),
            kind = FreelanceProject.Kind.FIXED_PRICE,
            posted = "5 hours ago",
            bidCount = 8,
            skills = listOf("UI/UX", "Figma", "Mobile Design", "Prototyping"),
            duration = "2–3 weeks",
            deliverables = listOf(
                "User flows and wireframes",
                "Hi-fi Figma screens (light + dark)",
                "Interactive prototype",
                "Design handoff notes",
            ),
            client = FreelanceProject.Client("Pulse Labs", "Remote · EU", 3, "100%"),
        ),
        FreelanceProject(
            id = "3",
            title = "Backend API Development",
            summary = "Build REST API for inventory management system",
            description = "Need a production-ready REST API for inventory, SKUs, and warehouse transfers. Prefer Node.js + PostgreSQL. Auth via JWT, OpenAPI docs, and Docker Compose for local runs.",
            budget = FreelanceProject.Budget.Hourly(50.0),
            kind = FreelanceProject.Kind.HOURLY,
            posted = "1 day ago",
            bidCount = 15,
            skills = listOf("Node.js", "PostgreSQL", "Docker", "AWS"),
            duration = "4–6 weeks",
            deliverables = listOf(
                "CRUD inventory API",
                "Auth + role middleware",
                "OpenAPI specification",
                "Docker Compose setup",
            ),
            client = FreelanceProject.Client("ShelfWise", "Remote · US", 12, "68%"),
        ),
        FreelanceProject(
            id = "4",
            title = "Content Writing - Tech Blog",
            summary = "Write 10 articles about AI and machine learning",
            description = "Produce ten long-form articles (1,200–1,800 words) on practical AI/ML topics for an engineering audience. SEO briefs provided; you own research, drafts, and one revision round.",
            budget = FreelanceProject.Budget.Fixed(800.0, 1500.0),
            kind = FreelanceProject.Kind.FIXED_PRICE,
            posted = "2 days ago",
            bidCount = 5,
            skills = listOf("Content Writing", "Tech Writing", "SEO", "AI"),
            duration = "3 weeks",
            deliverables = listOf(
                "10 published-ready articles",
                "Meta titles and descriptions",
                "Internal linking suggestions",
            ),
            client = FreelanceProject.Client("Signal Desk", "Remote · Worldwide", 21, "82%"),
        ),
        FreelanceProject(
            id = "5",
            title = "DevOps Setup & CI/CD Pipeline",
            summary = "Set up CI/CD pipeline for web application",
            description = "Greenfield web app needs GitHub Actions CI, staging/prod deploys to AWS EKS, and Terraform for the base cluster. Document runbooks for the in-house team.",
            budget = FreelanceProject.Budget.Hourly(75.0),
            kind = FreelanceProject.Kind.HOURLY,
            posted = "3 days ago",
            bidCount = 9,
            skills = listOf("Kubernetes", "GitHub Actions", "AWS", "Terraform"),
            duration = "2–3 weeks",
            deliverables = listOf(
                "CI workflows (lint, test, build)",
                "Staging + prod deploy pipelines",
                "Terraform modules for EKS",
                "Operator runbook",
            ),
            client = FreelanceProject.Client("Orbit Systems", "Remote · UK", 5, "90%"),
        ),
        FreelanceProject(
            id = "6",
            title = "Social Media Marketing Strategy",
            summary = "Develop 3-month social media marketing plan",
            description = "B2B SaaS company wants a three-month LinkedIn and X plan: content pillars, posting calendar, paid boost recommendations, and KPI dashboard.",
            budget = FreelanceProject.Budget.Fixed(1200.0, 2500.0),
            kind = FreelanceProject.Kind.FIXED_PRICE,
            posted = "4 days ago",
            bidCount = 7,
            skills = listOf("Social Media", "Marketing", "Content Strategy", "Analytics"),
            duration = "2 weeks",
            deliverables = listOf(
                "Strategy document",
                "90-day content calendar",
                "Paid boost plan",
                "KPI tracking sheet",
            ),
            client = FreelanceProject.Client("Clearpath CRM", "Remote · US", 6, "71%"),
        ),
    )

    fun project(id: String): FreelanceProject? = projects.firstOrNull { it.id == id }

    /** iOS search: title, summary or any skill, ignoring case. */
    fun search(query: String): List<FreelanceProject> {
        val q = query.trim()
        if (q.isEmpty()) return projects
        return projects.filter { p ->
            p.title.contains(q, true) || p.summary.contains(q, true) || p.skills.any { it.contains(q, true) }
        }
    }
}

/** The bid form's rules, as iOS `SubmitBidView.submit` checks them. Keys match jobshout.com's field names. */
data class BidForm(
    val amount: String = "",
    val hourlyRate: String = "",
    val estimatedHours: String = "",
    val proposal: String = "",
    val delivery: String = "",
) {
    fun errors(project: FreelanceProject): Map<String, String> {
        val e = linkedMapOf<String, String>()
        if (proposal.trim().length < 40) e["proposal"] = "Write at least a short proposal (40+ characters)."
        if (delivery.isBlank()) e["delivery_timeline"] = "How long will this take?"
        if (project.isHourly) {
            if ((hourlyRate.trim().toDoubleOrNull() ?: 0.0) <= 0) e["hourly_rate"] = "Enter a positive hourly rate."
            if ((estimatedHours.trim().toDoubleOrNull() ?: 0.0) <= 0) e["estimated_hours"] = "Estimate total hours."
        } else {
            val value = amount.trim().toDoubleOrNull() ?: 0.0
            val budget = project.budget
            when {
                value <= 0 -> e["amount"] = "Enter your fixed bid amount."
                budget is FreelanceProject.Budget.Fixed && value < budget.min ->
                    e["amount"] = "Below the client’s minimum ($${budget.min.toInt()})."
                budget is FreelanceProject.Budget.Fixed && value > budget.max * 1.5 ->
                    e["amount"] = "Far above the stated budget ($${budget.max.toInt()}). Explain why in the proposal if intentional."
            }
        }
        return e
    }
}

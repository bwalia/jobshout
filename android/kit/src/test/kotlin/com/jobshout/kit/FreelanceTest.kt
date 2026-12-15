package com.jobshout.kit

import com.jobshout.kit.domain.BidForm
import com.jobshout.kit.domain.FreelanceCatalog
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class FreelanceTest {
    private val swift = File(System.getProperty("openapi.spec")).parentFile.parentFile.parentFile
        .resolve("ios/JobShoutKit/Sources/JobShoutFeatures/Domain/FreelanceCatalog.swift").readText()

    @Test
    fun catalogMatchesIos() {
        fun all(key: String) = Regex("""\b$key: "([^"]*)"""").findAll(swift).map { it.groupValues[1] }.toList()
        assertEquals(all("id"), FreelanceCatalog.projects.map { it.id })
        assertEquals(all("title"), FreelanceCatalog.projects.map { it.title })
        assertEquals(all("description"), FreelanceCatalog.projects.map { it.description })
        assertEquals(Regex("""bidCount: (\d+)""").findAll(swift).map { it.groupValues[1].toInt() }.toList(),
            FreelanceCatalog.projects.map { it.bidCount })
        assertEquals(listOf("$2000 – $5000", "$1500 – $3000", "$50/hr", "$800 – $1500", "$75/hr", "$1200 – $2500"),
            FreelanceCatalog.projects.map { it.budget.display })
    }

    @Test
    fun searchLooksAtTitleSummaryAndSkills() {
        assertEquals(listOf("5"), FreelanceCatalog.search("terraform").map { it.id })
        assertEquals(listOf("2"), FreelanceCatalog.search("fitness").map { it.id })
        assertEquals(6, FreelanceCatalog.search("  ").size)
    }

    @Test
    fun bidRulesMatchIos() {
        val fixed = FreelanceCatalog.project("1")!!   // $2000 – $5000
        val hourly = FreelanceCatalog.project("3")!!  // $50/hr
        val proposal = "I have shipped three Next.js storefronts with checkout flows."
        val ok = BidForm(amount = "3000", proposal = proposal, delivery = "3 weeks")
        assertTrue(ok.errors(fixed).isEmpty())
        assertEquals(setOf("proposal", "delivery_timeline", "amount"), BidForm().errors(fixed).keys)
        assertEquals("Below the client’s minimum ($2000).", ok.copy(amount = "1500").errors(fixed)["amount"])
        assertTrue(ok.copy(amount = "7500").errors(fixed).isEmpty())          // 1.5 × max is allowed
        assertTrue(ok.copy(amount = "7501").errors(fixed)["amount"]!!.startsWith("Far above"))
        assertEquals(setOf("hourly_rate", "estimated_hours"), ok.errors(hourly).keys)
        assertTrue(ok.copy(hourlyRate = "55", estimatedHours = "120").errors(hourly).isEmpty())
    }
}

package com.jobshout.kit

import com.jobshout.kit.api.AgentSchema
import com.jobshout.kit.api.AgentSchemaField
import com.jobshout.kit.api.JobShoutJson
import com.jobshout.kit.domain.FieldKind
import com.jobshout.kit.domain.LaunchForm
import com.jobshout.kit.domain.kind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class LaunchFormTest {
    private val schema = JobShoutJson.decodeFromString(AgentSchema.serializer(), """
        {"builtin":"x","hint":"h","fields":[
          {"key":"topic","label":"Topic","required":true,"min_length":3,"group":"Brief"},
          {"key":"count","label":"Count","type":"number","required":false,"min":2,"group":"Brief"},
          {"key":"tone","label":"Tone","type":"select","required":false,"options":[{"label":"Warm","value":"warm"}]},
          {"key":"draft","label":"Draft only","type":"checkbox","required":false},
          {"key":"url","label":"URL","type":"repo","required":false,"default":"https://x"},
          {"key":"email","label":"Email","required":false}
        ],"require_any":[{"keys":["email","topic"]}],"surprise":1}
    """.trimIndent())

    @Test
    fun defaultsAndCheckboxes() {
        val f = LaunchForm(schema)
        assertEquals("false", f.value("draft"))
        assertEquals("https://x", f.value("url"))
    }

    @Test
    fun validationMatchesIos() {
        val f = LaunchForm(schema).with("topic", "ab").with("count", "1").with("tone", "cold")
        val e = f.fieldErrors()
        assertEquals("Topic needs at least 3 characters.", e["topic"])
        assertEquals("Count must be at least 2.", e["count"])
        assertEquals("Choose one of the options for Tone.", e["tone"])
        assertEquals("Count must be a whole number.", f.with("count", "x").fieldErrors()["count"])
        assertNull(f.submission())
    }

    @Test
    fun requireAnyGroup() {
        val f = LaunchForm(schema)
        assertEquals(listOf("Fill in one of: Email, Topic."), f.groupErrors())
    }

    @Test
    fun submissionDropsBlanksAndTrims() {
        val f = LaunchForm(schema).with("topic", "  rockets ").with("email", " ")
        assertEquals(mapOf("topic" to "rockets", "draft" to "false", "url" to "https://x"), f.submission())
    }

    @Test
    fun groupsKeepSchemaOrder() {
        assertEquals(listOf("Brief", ""), LaunchForm(schema).groups().map { it.first })
    }

    @Test
    fun unknownFieldTypeRendersAsText() {
        val f: AgentSchemaField = schema.fields.first { it.key == "url" }
        assertEquals(FieldKind.TEXT, f.kind)
    }
}

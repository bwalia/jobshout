package com.jobshout.kit.domain

import com.jobshout.kit.api.AgentSchema
import com.jobshout.kit.api.AgentSchemaField

enum class FieldKind { TEXT, TEXTAREA, NUMBER, SELECT, CHECKBOX, TAGS }

/** Unknown types (e.g. "repo") render as text rather than failing. */
val AgentSchemaField.kind: FieldKind
    get() = when (type) {
        "textarea" -> FieldKind.TEXTAREA
        "number" -> FieldKind.NUMBER
        "select" -> FieldKind.SELECT
        "checkbox" -> FieldKind.CHECKBOX
        "tags" -> FieldKind.TAGS
        else -> FieldKind.TEXT
    }

/**
 * The values and validation for one agent's launch form, driven entirely by
 * the server's schema: no per-agent code in the app. Same encoding as web and
 * iOS: checkboxes send "true"/"false", tags send "a, b".
 *
 * Immutable: the UI holds it in state and replaces it on every edit.
 */
data class LaunchForm(
    val schema: AgentSchema,
    val values: Map<String, String> = initialValues(schema),
    /** Errors only show after the first submit attempt. */
    val showErrors: Boolean = false,
) {
    val fields: List<AgentSchemaField> get() = schema.fields

    fun value(key: String): String = values[key].orEmpty()

    fun with(key: String, value: String) = copy(values = values + (key to value))

    fun fieldErrors(): Map<String, String> {
        val out = linkedMapOf<String, String>()
        for (field in schema.fields) {
            val v = value(field.key).trim()
            if (field.required && v.isEmpty()) {
                out[field.key] = "${field.label} is required."
                continue
            }
            if (v.isEmpty()) continue
            when (field.kind) {
                FieldKind.NUMBER -> {
                    val n = v.toIntOrNull()
                    if (n == null) out[field.key] = "${field.label} must be a whole number."
                    else if ((field.min ?: 0) > 0 && n < field.min!!) out[field.key] = "${field.label} must be at least ${field.min}."
                }
                FieldKind.SELECT -> {
                    val options = field.options.orEmpty()
                    if (options.isNotEmpty() && options.none { it.value == v }) {
                        out[field.key] = "Choose one of the options for ${field.label}."
                    }
                }
                else -> {
                    val minLength = field.minLength ?: 0
                    if (minLength > 0 && v.length < minLength) {
                        out[field.key] = "${field.label} needs at least $minLength characters."
                    }
                }
            }
        }
        return out
    }

    /** Unmet "fill at least one of" groups, as the question to show. */
    fun groupErrors(): List<String> = schema.requireAny.orEmpty().mapNotNull { group ->
        if (group.keys.any { value(it).isNotBlank() }) return@mapNotNull null
        val labels = group.keys.mapNotNull { key -> schema.fields.firstOrNull { it.key == key }?.label }
        group.question ?: "Fill in one of: ${labels.joinToString(", ")}."
    }

    val isValid: Boolean get() = fieldErrors().isEmpty() && groupErrors().isEmpty()

    /** The values to send (blank ones dropped), or null when invalid. */
    fun submission(): Map<String, String>? {
        if (!isValid) return null
        return schema.fields.mapNotNull { f -> value(f.key).trim().takeIf { it.isNotEmpty() }?.let { f.key to it } }.toMap()
    }

    /** Consecutive fields sharing a group title share a section, in schema order. */
    fun groups(): List<Pair<String, List<AgentSchemaField>>> {
        val out = mutableListOf<Pair<String, MutableList<AgentSchemaField>>>()
        for (f in schema.fields) {
            val title = f.group.orEmpty()
            if (out.lastOrNull()?.first == title) out.last().second += f else out += title to mutableListOf(f)
        }
        return out
    }

    companion object {
        fun initialValues(schema: AgentSchema): Map<String, String> = buildMap {
            for (f in schema.fields) {
                val d = f.default
                if (!d.isNullOrEmpty()) put(f.key, d) else if (f.kind == FieldKind.CHECKBOX) put(f.key, "false")
            }
        }
    }
}

/** "a, b" <-> ["a", "b"], matching the web's tag input. */
object Tags {
    fun parse(raw: String): List<String> = raw.split(',').map { it.trim() }.filter { it.isNotEmpty() }
    fun join(tags: List<String>): String = tags.joinToString(", ")
}

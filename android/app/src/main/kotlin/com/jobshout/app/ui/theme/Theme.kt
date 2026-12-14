package com.jobshout.app.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

// docs/brand/BRAND.md palette.
object Brand {
    val Raspberry = Color(0xFFCC3A63) // UI primary: every primary action
    val Rose = Color(0xFFFF3D6E)
    val Amber = Color(0xFFFF9A3C)
    val Live = Color(0xFFFFC23D)
    val Plum = Color(0xFF1A0F18)
    val Ink = Color(0xFF1C1714)
    val Cream = Color(0xFFFFF7EB)
    val Beige = Color(0xFFF9F0E0)
    val Sage = Color(0xFFA2AB73)
}

private val Light = lightColorScheme(
    primary = Brand.Raspberry,
    onPrimary = Color.White,
    secondary = Brand.Amber,
    secondaryContainer = Color(0xFFF6DCE3),
    onSecondaryContainer = Color(0xFF5A1429),
    outline = Color(0xFFB9ABA0),
    background = Brand.Beige,
    onBackground = Brand.Ink,
    surface = Brand.Beige,
    onSurface = Brand.Ink,
    surfaceContainer = Brand.Cream,
    surfaceContainerLow = Brand.Cream,
    surfaceContainerHigh = Color(0xFFF3E6CF),
)

private val Dark = darkColorScheme(
    primary = Brand.Rose,
    onPrimary = Color.White,
    secondary = Brand.Amber,
    secondaryContainer = Color(0xFF5A1D33),
    onSecondaryContainer = Brand.Cream,
    background = Brand.Plum,
    onBackground = Brand.Cream,
    surface = Brand.Plum,
    onSurface = Brand.Cream,
    surfaceContainer = Color(0xFF2A1D27),
    surfaceContainerLow = Color(0xFF231821),
    surfaceContainerHigh = Color(0xFF342431),
)

@Composable
fun JobShoutTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = if (isSystemInDarkTheme()) Dark else Light, content = content)
}

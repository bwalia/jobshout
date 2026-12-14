package com.jobshout.app.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.jobshout.app.AppModel
import com.jobshout.app.MainActivity
import com.jobshout.app.platform.GoogleSignIn
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.kit.api.ApiError
import kotlinx.coroutines.launch

@Composable
fun SignInScreen(model: AppModel, activity: MainActivity) {
    var register by rememberSaveable { mutableStateOf(false) }
    var email by rememberSaveable { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var fullName by rememberSaveable { mutableStateOf("") }
    var orgName by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var googleEnabled by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val callback by activity.googleCallback.collectAsState()

    LaunchedEffect(Unit) { googleEnabled = model.googleEnabled() }

    // The Custom Tab came back with jobshout://auth/google?…
    LaunchedEffect(callback) {
        val outcome = callback ?: return@LaunchedEffect
        activity.googleCallback.value = null
        when (outcome) {
            is GoogleSignIn.Outcome.Failed -> error = outcome.message
            is GoogleSignIn.Outcome.Ticket -> {
                busy = true; error = null
                try { model.signInWithGoogle(outcome.ticket) } catch (e: Exception) { error = ApiError.from(e).message }
                busy = false
            }
        }
    }

    val canSubmit = email.contains("@") && password.length >= (if (register) 8 else 1) &&
        (!register || (fullName.trim().length >= 2 && orgName.trim().length >= 2))

    fun submit() = scope.launch {
        busy = true; error = null
        try {
            if (register) model.register(email, password, fullName, orgName) else model.signIn(email, password)
        } catch (e: Exception) {
            error = ApiError.from(e).message
        } finally {
            busy = false
        }
    }

    Column(
        Modifier.fillMaxSize().safeDrawingPadding().imePadding().verticalScroll(rememberScrollState()).padding(24.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Spacer(Modifier.height(24.dp))
        Text("JobShout", style = MaterialTheme.typography.displaySmall, fontWeight = FontWeight.Bold)
        Text("Call agents, watch the work, approve what matters.", color = MaterialTheme.colorScheme.onSurfaceVariant)
        Spacer(Modifier.height(12.dp))

        if (googleEnabled) {
            OutlinedButton(
                onClick = {
                    error = null
                    val start = model.environment.googleStartUrl(
                        intent = if (register) "signup" else "login",
                        orgName = if (register) orgName else null,
                    )
                    GoogleSignIn.open(activity, start.toString())
                },
                enabled = !busy,
                modifier = Modifier.fillMaxWidth().height(48.dp).testTag("google-sign-in"),
            ) { Text(if (register) "Sign up with Google" else "Continue with Google", fontWeight = FontWeight.SemiBold) }
            Text("Or use your email below.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }

        SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
            listOf("Sign in", "Create account").forEachIndexed { i, label ->
                SegmentedButton(
                    selected = register == (i == 1),
                    onClick = { register = i == 1 },
                    shape = SegmentedButtonDefaults.itemShape(i, 2),
                ) { Text(label) }
            }
        }

        OutlinedTextField(
            email, { email = it }, label = { Text("Email") }, singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, imeAction = ImeAction.Next),
            modifier = Modifier.fillMaxWidth().testTag("email"),
        )
        OutlinedTextField(
            password, { password = it }, label = { Text("Password") }, singleLine = true,
            visualTransformation = PasswordVisualTransformation(),
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = if (register) ImeAction.Next else ImeAction.Done),
            modifier = Modifier.fillMaxWidth().testTag("password"),
        )
        if (register) {
            OutlinedTextField(fullName, { fullName = it }, label = { Text("Your name") }, singleLine = true, modifier = Modifier.fillMaxWidth())
            OutlinedTextField(orgName, { orgName = it }, label = { Text("Organisation") }, singleLine = true, modifier = Modifier.fillMaxWidth())
        }

        error?.let { ErrorBanner(it, Modifier.padding(horizontal = 0.dp)) }

        Button(
            onClick = { submit() },
            enabled = canSubmit && !busy,
            modifier = Modifier.fillMaxWidth().height(48.dp).testTag("submit"),
        ) {
            if (busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
            else Text(if (register) "Create account" else "Sign in", fontWeight = FontWeight.SemiBold)
        }
        Text(
            "Connected to ${model.environment.displayName}.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.testTag("connected-env"),
        )
    }
}

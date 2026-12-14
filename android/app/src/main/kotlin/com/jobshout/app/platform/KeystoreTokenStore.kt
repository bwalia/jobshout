package com.jobshout.app.platform

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import com.jobshout.kit.api.JobShoutJson
import com.jobshout.kit.auth.StoredSession
import com.jobshout.kit.auth.TokenStore
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * The session, AES-GCM encrypted with a non-exportable Android Keystore key.
 * The Android counterpart of the iOS Keychain item
 * (`AfterFirstUnlockThisDeviceOnly`): readable after first unlock, never
 * backed up (see data_extraction_rules.xml), gone if the key is.
 */
class KeystoreTokenStore(context: Context) : TokenStore {
    private val prefs = context.getSharedPreferences("session", Context.MODE_PRIVATE)

    override fun load(): StoredSession? {
        val blob = prefs.getString(KEY, null) ?: return null
        return runCatching {
            val bytes = Base64.decode(blob, Base64.NO_WRAP)
            val cipher = Cipher.getInstance(TRANSFORM)
            cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, bytes, 0, IV_LEN))
            val plain = cipher.doFinal(bytes, IV_LEN, bytes.size - IV_LEN)
            JobShoutJson.decodeFromString(StoredSession.serializer(), plain.decodeToString())
        }.getOrElse {
            // Key lost (e.g. restored onto another device): start signed out.
            clear(); null
        }
    }

    override fun save(session: StoredSession) {
        val cipher = Cipher.getInstance(TRANSFORM)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val sealed = cipher.iv + cipher.doFinal(JobShoutJson.encodeToString(StoredSession.serializer(), session).encodeToByteArray())
        check(prefs.edit().putString(KEY, Base64.encodeToString(sealed, Base64.NO_WRAP)).commit()) {
            "Couldn't store your sign-in securely."
        }
    }

    override fun clear() {
        prefs.edit().remove(KEY).commit()
    }

    private fun key(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getEntry(ALIAS, null) as? KeyStore.SecretKeyEntry)?.let { return it.secretKey }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        gen.init(
            KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return gen.generateKey()
    }

    private companion object {
        const val ALIAS = "jobshout.session"
        const val KEY = "blob"
        const val TRANSFORM = "AES/GCM/NoPadding"
        const val IV_LEN = 12
    }
}

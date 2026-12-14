package com.jobshout.kit

import com.jobshout.kit.auth.RefreshOutcome
import com.jobshout.kit.auth.SessionManager
import com.jobshout.kit.auth.StoredSession
import com.jobshout.kit.auth.TokenStore
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger

class SessionManagerTest {
    private class MemoryStore(var s: StoredSession? = null) : TokenStore {
        override fun load() = s
        override fun save(session: StoredSession) { s = session }
        override fun clear() { s = null }
    }

    private val start = StoredSession("a1", "r1", "d1", "u1")

    @Test
    fun concurrent401sShareOneRefresh() = runTest {
        val calls = AtomicInteger()
        val m = SessionManager(MemoryStore(start)) { rt ->
            calls.incrementAndGet(); delay(50)
            RefreshOutcome.Renewed(StoredSession("a2", "r2", "d1", "u1").also { assertEquals("r1", rt) })
        }
        val results = (1..5).map { async { m.renewAccessToken("a1") } }.awaitAll()
        assertTrue(results.all { it })
        assertEquals(1, calls.get())
        assertEquals("a2", m.currentAccessToken())
    }

    @Test
    fun alreadyRenewedTokenSkipsRefresh() = runTest {
        val calls = AtomicInteger()
        val m = SessionManager(MemoryStore(start)) { calls.incrementAndGet(); RefreshOutcome.Rejected }
        assertTrue(m.renewAccessToken("an-old-token"))
        assertEquals(0, calls.get())
    }

    @Test
    fun rejectedRefreshEndsTheSessionAndTellsTheApp() = runTest {
        val store = MemoryStore(start)
        var ended = false
        val m = SessionManager(store) { RefreshOutcome.Rejected }
        m.onSessionEnded { ended = true }
        assertFalse(m.renewAccessToken("a1"))
        assertTrue(ended)
        assertNull(m.current)
        assertNull(store.s)
    }

    @Test
    fun networkFailureKeepsTheSession() = runTest {
        val m = SessionManager(MemoryStore(start)) { throw java.io.IOException("offline") }
        assertFalse(m.renewAccessToken("a1"))
        assertEquals(start, m.current)
    }
}

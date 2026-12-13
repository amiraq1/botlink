package com.botlink.android.core.network

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import io.ktor.http.headersOf
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class GroupsApiTest {
    private val base = BaseUrl.parse("https://botlink.example")!!

    private fun api(body: String, status: HttpStatusCode = HttpStatusCode.OK): GroupsApi {
        val engine = MockEngine { respond(body, status, headersOf("Content-Type", "application/json")) }
        val http = HttpClient(engine) {
            expectSuccess = false
            followRedirects = false
        }
        val sessions = FakeSessions("cookie")
        val client = BotlinkClient(http, base, sessions, SessionExpiryHandler(sessions) {})
        return GroupsApi(client)
    }

    @Test
    fun `an unknown status maps to Unknown`() = runTest {
        val body = """[{"id":1,"name":"G","description":"","topic":"","status":"archived",""" +
            """"turnMode":"auto_round_robin","turnSeq":1,"maxTurns":6,""" +
            """"memberCount":2,"onlineCount":1,"messageCount":0,""" +
            """"createdAt":1,"updatedAt":2}]"""
        val result = api(body).listGroups()
        assertTrue(result is ApiResult.Success)
        val group = (result as ApiResult.Success).value.first()
        assertEquals(com.botlink.android.core.model.GroupStatus.Unknown, group.status)
    }

    @Test
    fun `extra fields are ignored`() = runTest {
        val body = """[{"id":1,"name":"G","description":"","topic":"","status":"running",""" +
            """"turnMode":"auto_round_robin","turnSeq":1,"maxTurns":6,""" +
            """"memberCount":2,"onlineCount":1,"messageCount":0,""" +
            """"createdAt":1,"updatedAt":2,"extraField":"x"}]"""
        val result = api(body).listGroups()
        assertTrue(result is ApiResult.Success)
    }

    @Test
    fun `an empty body is Malformed`() = runTest {
        val result = api("").listGroups()
        assertTrue(result is ApiResult.Failure)
        assertTrue((result as ApiResult.Failure).error is ApiError.Malformed)
    }

    @Test
    fun `a 401 is Unauthorized`() = runTest {
        val engine =
            MockEngine {
                respond("{}", HttpStatusCode.Unauthorized, headersOf("Content-Type", "application/json"))
            }
        val http = HttpClient(engine) {
            expectSuccess = false
            followRedirects = false
        }
        val sessions = FakeSessions("cookie")
        val client = BotlinkClient(http, base, sessions, SessionExpiryHandler(sessions) {})
        val result = GroupsApi(client).listGroups()
        assertTrue(result is ApiResult.Failure)
        val error = (result as ApiResult.Failure).error
        assertTrue(error is ApiError.Unauthorized || error is ApiError.BadCredentials)
    }
}

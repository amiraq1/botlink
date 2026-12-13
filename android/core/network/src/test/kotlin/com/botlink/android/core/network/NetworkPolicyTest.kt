package com.botlink.android.core.network

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.MockRequestHandleScope
import io.ktor.client.engine.mock.respond
import io.ktor.client.request.HttpRequestData
import io.ktor.client.request.HttpResponseData
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpMethod
import io.ktor.http.HttpStatusCode
import io.ktor.http.headersOf
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NetworkPolicyTest {
    private val base = BaseUrl.parse("https://botlink.example")!!

    @Test
    fun `sends no Origin and no Sec-Fetch-Site`() = runTest {
        val seen = mutableListOf<HttpRequestData>()
        val client = client(seen) { respondJson("{}", HttpStatusCode.OK) }

        client.send(HttpMethod.Get, "/api/auth/me")

        assertEquals(1, seen.size)
        assertNull(seen[0].headers[HttpHeaders.Origin])
        assertNull(seen[0].headers["Sec-Fetch-Site"])
    }

    @Test
    fun `attaches the cookie for the configured origin only`() = runTest {
        val seen = mutableListOf<HttpRequestData>()
        val sessions = FakeSessions("cookie-a")
        val client = client(seen) { respondJson("{}", HttpStatusCode.OK) }

        client.send(HttpMethod.Get, "/api/auth/me")

        assertEquals("botlink_admin=cookie-a", seen[0].headers[HttpHeaders.Cookie])
        assertEquals("https", base.scheme)
        assertEquals(443, base.port)
    }

    @Test
    fun `a 3xx is an error and is not followed`() = runTest {
        val seen = mutableListOf<HttpRequestData>()
        val client =
            botlinkClient(seen, FakeSessions("cookie-a")) {
                respond("", HttpStatusCode.Found, headersOf(HttpHeaders.Location, "https://elsewhere.example"))
            }

        val result = client.send(HttpMethod.Get, "/api/auth/me")

        assertEquals(ApiResult.Failure(ApiError.Redirected(302)), result)
        assertEquals("redirect must not be followed", 1, seen.size)
    }

    @Test
    fun `401 without a cookie means bad credentials, not an expired session`() = runTest {
        var expired = 0
        val sessions = FakeSessions(null)
        val client =
            botlinkClient(mutableListOf(), sessions, onExpired = { expired++ }) {
                respondJson("""{"error":"unauthorized"}""", HttpStatusCode.Unauthorized)
            }

        val result = client.send(HttpMethod.Get, "/api/auth/me")

        assertEquals(ApiResult.Failure(ApiError.BadCredentials), result)
        assertEquals(0, expired)
    }

    @Test
    fun `401 with a cookie clears the session once`() = runTest {
        var expired = 0
        val sessions = FakeSessions("old")
        val client =
            botlinkClient(mutableListOf(), sessions, onExpired = { expired++ }) {
                respondJson("""{"error":"unauthorized"}""", HttpStatusCode.Unauthorized)
            }

        val first = client.send(HttpMethod.Get, "/api/rooms")
        val second = client.send(HttpMethod.Get, "/api/rooms")

        assertEquals(ApiResult.Failure(ApiError.Unauthorized), first)
        assertEquals(ApiResult.Failure(ApiError.BadCredentials), second)
        assertNull(sessions.cookie)
        assertEquals(1, expired)
    }

    @Test
    fun `429 keeps Retry-After`() = runTest {
        val client =
            botlinkClient(mutableListOf(), FakeSessions(null)) {
                respond(
                    """{"error":"slow down"}""",
                    HttpStatusCode.TooManyRequests,
                    headersOf(HttpHeaders.RetryAfter, "7")
                )
            }

        val result = client.send(HttpMethod.Post, "/api/auth/login", "{}")

        assertEquals(ApiResult.Failure(ApiError.RateLimited(7)), result)
    }

    @Test
    fun `a server error message is kept but not trusted`() = runTest {
        val client =
            botlinkClient(mutableListOf(), FakeSessions(null)) {
                respondJson("""{"error":"bad request"}""", HttpStatusCode.BadRequest)
            }

        val result = client.send(HttpMethod.Post, "/api/auth/login", "{}")

        assertEquals(ApiResult.Failure(ApiError.Http(400, "bad request")), result)
    }

    @Test
    fun `login stores the issued cookie`() = runTest {
        val seen = mutableListOf<HttpRequestData>()
        val client =
            botlinkClient(seen, FakeSessions(null)) {
                respond(
                    """{"ok":true}""",
                    HttpStatusCode.OK,
                    headersOf(HttpHeaders.SetCookie, "botlink_admin=issued; Path=/; HttpOnly")
                )
            }
        val api = AuthApi(client)

        val result = api.login("secret")

        assertEquals(ApiResult.Success(IssuedSession("issued", "https://botlink.example:443")), result)
        // The content type travels on the body, not in the request header map.
        assertEquals(ContentType.Application.Json, seen[0].body.contentType)
    }

    @Test
    fun `login without a Set-Cookie is an error`() = runTest {
        val client =
            botlinkClient(mutableListOf(), FakeSessions(null)) {
                respondJson("""{"ok":true}""", HttpStatusCode.OK)
            }

        val result = AuthApi(client).login("secret")

        assertTrue(result is ApiResult.Failure)
    }

    @Test
    fun `base URL matching includes scheme, host and port`() {
        val url = io.ktor.http.Url("https://botlink.example/api/auth/me")
        assertTrue(base.matches(url))
        assertFalse(base.matches(io.ktor.http.Url("http://botlink.example/api/auth/me")))
        assertFalse(base.matches(io.ktor.http.Url("https://other.example/api/auth/me")))
        assertFalse(base.matches(io.ktor.http.Url("https://botlink.example:8443/api/auth/me")))
    }

    @Test
    fun `only http and https base URLs are accepted`() {
        assertNull(BaseUrl.parse("ftp://botlink.example"))
        assertNull(BaseUrl.parse("not a url"))
        assertEquals("https", BaseUrl.parse("https://botlink.example")?.scheme)
        assertEquals(8080, BaseUrl.parse("http://10.0.2.2:8080")?.port)
    }

    private fun client(
        seen: MutableList<HttpRequestData>,
        handler: suspend MockRequestHandleScope.(HttpRequestData) -> HttpResponseData
    ): BotlinkClient = botlinkClient(seen, FakeSessions("cookie-a"), onExpired = {}, handler = handler)

    private fun botlinkClient(
        seen: MutableList<HttpRequestData>,
        sessions: FakeSessions,
        onExpired: () -> Unit = {},
        handler: suspend MockRequestHandleScope.(HttpRequestData) -> HttpResponseData
    ): BotlinkClient {
        val engine =
            MockEngine { request ->
                seen.add(request)
                handler(request)
            }
        val http =
            HttpClient(engine) {
                expectSuccess = false
                followRedirects = false
            }
        return BotlinkClient(
            http = http,
            baseUrl = base,
            sessions = sessions,
            expiry = SessionExpiryHandler(sessions, onExpired)
        )
    }

    private fun MockRequestHandleScope.respondJson(body: String, status: HttpStatusCode): HttpResponseData =
        respond(body, status, headersOf(HttpHeaders.ContentType, "application/json"))
}

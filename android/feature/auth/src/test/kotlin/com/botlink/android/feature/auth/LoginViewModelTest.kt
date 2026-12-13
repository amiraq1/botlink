package com.botlink.android.feature.auth

import com.botlink.android.core.datastore.session.SessionLoad
import com.botlink.android.core.network.ApiError
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class LoginViewModelTest {
    private val dispatcher = UnconfinedTestDispatcher()

    @Before
    fun setUp() {
        Dispatchers.setMain(dispatcher)
    }

    @After
    fun tearDown() {
        Dispatchers.resetMain()
    }

    @Test
    fun `success signs in and drops the password`() = runTest {
        var signedIn = 0
        val gateway = FakeGateway(LoginResult.Success)
        val viewModel = LoginViewModel(gateway, { signedIn++ })

        viewModel.onPasswordChange("secret")
        viewModel.submit()

        assertEquals(1, signedIn)
        assertEquals("", viewModel.state.value.password)
        assertNull(viewModel.state.value.error)
        assertFalse(viewModel.state.value.submitting)
        assertEquals(listOf("secret"), gateway.passwords)
    }

    @Test
    fun `a wrong password shows an inline error and keeps the field`() = runTest {
        val viewModel = LoginViewModel(FakeGateway(LoginResult.Failure(ApiError.BadCredentials))) {}

        viewModel.onPasswordChange("wrong")
        viewModel.submit()

        assertEquals(LoginError.InvalidPassword, viewModel.state.value.error)
        assertEquals("wrong", viewModel.state.value.password)
        assertFalse(viewModel.state.value.submitting)
    }

    @Test
    fun `a redirect is reported as a server address problem`() = runTest {
        val viewModel = LoginViewModel(FakeGateway(LoginResult.Failure(ApiError.Redirected(302)))) {}

        viewModel.onPasswordChange("secret")
        viewModel.submit()

        assertEquals(LoginError.Redirected, viewModel.state.value.error)
    }

    @Test
    fun `a throttled login keeps Retry-After`() = runTest {
        val viewModel = LoginViewModel(FakeGateway(LoginResult.Failure(ApiError.RateLimited(9)))) {}

        viewModel.onPasswordChange("secret")
        viewModel.submit()

        assertEquals(LoginError.RateLimited(9), viewModel.state.value.error)
    }

    @Test
    fun `a server error keeps the server message verbatim`() = runTest {
        val viewModel =
            LoginViewModel(FakeGateway(LoginResult.Failure(ApiError.Http(400, "bad request")))) {}

        viewModel.onPasswordChange("secret")
        viewModel.submit()

        assertEquals(LoginError.Server("bad request"), viewModel.state.value.error)
    }

    @Test
    fun `a storage failure is not a wrong password`() = runTest {
        var signedIn = 0
        val viewModel = LoginViewModel(FakeGateway(LoginResult.StorageFailure), { signedIn++ })

        viewModel.onPasswordChange("secret")
        viewModel.submit()

        assertEquals(LoginError.Storage, viewModel.state.value.error)
        assertEquals(0, signedIn)
    }

    @Test
    fun `an empty password never reaches the network`() = runTest {
        val gateway = FakeGateway(LoginResult.Success)
        val viewModel = LoginViewModel(gateway) {}

        viewModel.submit()

        assertTrue(gateway.passwords.isEmpty())
        assertNull(viewModel.state.value.error)
    }

    @Test
    fun `typing clears a previous error`() = runTest {
        val viewModel = LoginViewModel(FakeGateway(LoginResult.Failure(ApiError.BadCredentials))) {}

        viewModel.onPasswordChange("wrong")
        viewModel.submit()
        viewModel.onPasswordChange("wrong2")

        assertNull(viewModel.state.value.error)
    }
}

private class FakeGateway(private val result: LoginResult) : AuthGateway {
    val passwords = mutableListOf<String>()

    override suspend fun login(password: String): LoginResult {
        passwords.add(password)
        return result
    }

    override suspend fun logout() = Unit

    override suspend fun restore(): SessionLoad = SessionLoad.SignedOut
}

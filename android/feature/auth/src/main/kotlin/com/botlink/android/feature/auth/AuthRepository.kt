package com.botlink.android.feature.auth

import com.botlink.android.core.datastore.session.Session
import com.botlink.android.core.datastore.session.SessionLoad
import com.botlink.android.core.datastore.session.SessionStore
import com.botlink.android.core.network.ApiError
import com.botlink.android.core.network.ApiResult
import com.botlink.android.core.network.AuthApi
import java.io.IOException
import java.security.GeneralSecurityException

sealed interface LoginResult {
    data object Success : LoginResult

    data class Failure(val error: ApiError) : LoginResult

    /** The cookie was issued but could not be encrypted and stored. */
    data object StorageFailure : LoginResult
}

/** What the ViewModel needs; a fake replaces it in unit tests. */
interface AuthGateway {
    suspend fun login(password: String): LoginResult

    suspend fun logout()

    suspend fun restore(): SessionLoad
}

/**
 * Turns a password into an encrypted session, and a logout into a wipe.
 *
 * The password lives only in this call. It is never stored, never put in a
 * saved-state bundle, and never logged.
 */
class AuthRepository(
    private val api: AuthApi,
    private val sessions: SessionStore,
    private val clock: () -> Long = System::currentTimeMillis
) : AuthGateway {
    override suspend fun login(password: String): LoginResult {
        return when (val result = api.login(password)) {
            is ApiResult.Failure -> LoginResult.Failure(result.error)
            is ApiResult.Success -> {
                val issued = result.value
                try {
                    sessions.save(Session(issued.cookie, issued.baseUrl, clock()))
                } catch (ignored: GeneralSecurityException) {
                    return LoginResult.StorageFailure
                } catch (ignored: IOException) {
                    return LoginResult.StorageFailure
                }
                LoginResult.Success
            }
        }
    }

    override suspend fun logout() {
        // Local state goes first: a server that is down must not keep the user
        // signed in on this device.
        sessions.clear()
        api.logout()
    }

    override suspend fun restore(): SessionLoad = sessions.load()
}

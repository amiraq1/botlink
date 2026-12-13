package com.botlink.android

import android.content.Context
import com.botlink.android.core.datastore.session.SessionStorage
import com.botlink.android.core.datastore.session.SessionStore
import com.botlink.android.core.network.AuthApi
import com.botlink.android.core.network.BaseUrl
import com.botlink.android.core.network.BotlinkClient
import com.botlink.android.core.network.BotlinkHttpClientFactory
import com.botlink.android.core.network.SessionExpiryHandler
import com.botlink.android.feature.auth.AuthRepository
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow

/**
 * Manual composition root. The module graph is small enough that a DI framework
 * would add generated code without removing a decision.
 */
class AppContainer(context: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    val sessions: SessionStore =
        SessionStorage.create(
            context = context.applicationContext,
            scope = scope,
            onCorrupt = { reason -> android.util.Log.w(TAG, "session unreadable: $reason") }
        )

    /** Null when BASE_URL is not a usable http(s) URL; login shows that state. */
    val baseUrl: BaseUrl? = BaseUrl.parse(BuildConfig.BASE_URL)

    private val sessionEnded = MutableSharedFlow<Unit>(extraBufferCapacity = 1)

    /** Emits once when the server rejects the stored cookie. */
    val sessionEndedEvents: SharedFlow<Unit> = sessionEnded

    private val sessionSource = StoreSessionSource(sessions)

    val authRepository: AuthRepository? =
        baseUrl?.let { url ->
            val client =
                BotlinkClient(
                    // BuildConfig.DEBUG is always false in release, so R8 folds
                    // this to false and drops the logging plugin entirely.
                    http =
                    BotlinkHttpClientFactory.create(
                        logHeaders = BuildConfig.DEBUG && BuildConfig.LOG_HEADERS
                    ),
                    baseUrl = url,
                    sessions = sessionSource,
                    expiry =
                    SessionExpiryHandler(sessionSource) {
                        sessionEnded.tryEmit(Unit)
                    }
                )
            AuthRepository(AuthApi(client), sessions)
        }

    private companion object {
        const val TAG = "BotlinkApp"
    }
}

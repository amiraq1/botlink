package com.botlink.android.core.network

import com.botlink.android.core.model.GroupStatus
import com.botlink.android.core.model.GroupSummary
import com.botlink.android.core.model.TurnMode
import io.ktor.http.HttpMethod
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json

class GroupsApi(private val client: BotlinkClient, private val json: Json = Json { ignoreUnknownKeys = true }) {
    suspend fun listGroups(): ApiResult<List<GroupSummary>> =
        when (val result = client.send(HttpMethod.Get, "/api/admin/groups")) {
            is ApiResult.Failure -> result
            is ApiResult.Success -> {
                val body = result.value.body.orEmpty()
                try {
                    val dtos = json.decodeFromString(ListSerializer(GroupSummaryDto.serializer()), body)
                    ApiResult.Success(dtos.map { it.toDomain() })
                } catch (e: CancellationException) {
                    throw e
                } catch (e: kotlinx.serialization.SerializationException) {
                    ApiResult.Failure(ApiError.Malformed(e.message))
                }
            }
        }
}

@Serializable
data class GroupSummaryDto(
    val id: Int,
    val name: String,
    val description: String = "",
    val topic: String = "",
    val status: String,
    val turnMode: String,
    val turnSeq: Int,
    val maxTurns: Int,
    val memberCount: Int,
    val onlineCount: Int,
    val messageCount: Int = 0,
    val createdAt: Long = 0,
    val updatedAt: Long = 0,
    val endReason: String? = null,
    val budgetMicros: Long? = null,
    val policyId: Int? = null
)

fun GroupSummaryDto.toDomain(): GroupSummary = GroupSummary(
    id = id.toString(),
    name = name,
    status = GroupStatus.fromWire(status),
    turnMode = TurnMode.fromWire(turnMode),
    turnSeq = turnSeq,
    maxTurns = maxTurns,
    memberCount = memberCount,
    onlineCount = onlineCount,
    lastActivityEpochMillis = updatedAt.takeIf { it > 0L }
)

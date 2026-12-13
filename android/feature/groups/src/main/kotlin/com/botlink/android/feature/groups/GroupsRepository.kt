package com.botlink.android.feature.groups

import com.botlink.android.core.database.GroupSummaryDao
import com.botlink.android.core.database.toDomain
import com.botlink.android.core.database.toEntity
import com.botlink.android.core.model.GroupSummary
import com.botlink.android.core.network.ApiResult
import com.botlink.android.core.network.GroupsApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

interface GroupsRepository {
    fun observeGroups(): Flow<List<GroupSummary>>

    suspend fun refresh(): ApiResult<Unit>

    suspend fun clearCache()
}

class CachedGroupsRepository(private val dao: GroupSummaryDao, private val api: GroupsApi) : GroupsRepository {
    private val refreshMutex = Mutex()

    override fun observeGroups(): Flow<List<GroupSummary>> = dao.observeAll().map { rows -> rows.map { it.toDomain() } }

    override suspend fun refresh(): ApiResult<Unit> = refreshMutex.withLock {
        when (val result = api.listGroups()) {
            is ApiResult.Success -> {
                dao.replaceAll(result.value.map { it.toEntity() })
                ApiResult.Success(Unit)
            }

            is ApiResult.Failure -> result
        }
    }

    override suspend fun clearCache() {
        dao.deleteAll()
    }
}

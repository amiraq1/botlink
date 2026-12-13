package com.botlink.android.core.database

import androidx.room.Dao
import androidx.room.Insert
import androidx.room.OnConflictStrategy
import androidx.room.Query
import androidx.room.Transaction
import kotlinx.coroutines.flow.Flow

@Dao
interface GroupSummaryDao {
    @Query("SELECT * FROM group_summaries ORDER BY updatedAtEpochMs DESC")
    fun observeAll(): Flow<List<GroupSummaryEntity>>

    @Query("SELECT * FROM group_summaries ORDER BY updatedAtEpochMs DESC")
    suspend fun getAll(): List<GroupSummaryEntity>

    @Insert(onConflict = OnConflictStrategy.REPLACE)
    suspend fun upsertAll(list: List<GroupSummaryEntity>)

    @Query("DELETE FROM group_summaries")
    suspend fun deleteAll()

    @Transaction
    suspend fun replaceAll(list: List<GroupSummaryEntity>) {
        deleteAll()
        upsertAll(list)
    }
}

package com.botlink.android.core.database

import androidx.room.Entity
import androidx.room.PrimaryKey

@Entity(tableName = "group_summaries")
data class GroupSummaryEntity(
    @PrimaryKey val id: String,
    val name: String,
    val status: String,
    val turnMode: String,
    val turnSeq: Int,
    val maxTurns: Int,
    val memberCount: Int,
    val onlineCount: Int,
    val updatedAtEpochMs: Long
)

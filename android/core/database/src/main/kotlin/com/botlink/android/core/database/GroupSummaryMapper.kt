package com.botlink.android.core.database

import com.botlink.android.core.model.GroupStatus
import com.botlink.android.core.model.GroupSummary
import com.botlink.android.core.model.TurnMode

fun GroupSummaryEntity.toDomain(): GroupSummary = GroupSummary(
    id = id,
    name = name,
    status = GroupStatus.fromWire(status),
    turnMode = TurnMode.fromWire(turnMode),
    turnSeq = turnSeq,
    maxTurns = maxTurns,
    memberCount = memberCount,
    onlineCount = onlineCount,
    lastActivityEpochMillis = updatedAtEpochMs.takeIf { it > 0L }
)

fun GroupSummary.toEntity(): GroupSummaryEntity = GroupSummaryEntity(
    id = id,
    name = name,
    status = status.wire,
    turnMode = turnMode.wire,
    turnSeq = turnSeq,
    maxTurns = maxTurns,
    memberCount = memberCount,
    onlineCount = onlineCount,
    updatedAtEpochMs = lastActivityEpochMillis ?: 0L
)

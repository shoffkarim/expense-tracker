package main

import (
	"time"
)

// GoalSchedule describes recurring deposits. Monthly days absent from a month
// are deliberately skipped rather than moved to another date.
type GoalSchedule struct {
	Mode        string        `json:"mode"`
	Days        map[int]int64 `json:"days,omitempty"`
	Weekday     int           `json:"weekday"`
	AmountMinor int64         `json:"amountMinor"`
}

type GoalInstallment struct {
	Payments    []GoalPayment `json:"payments"`
	Date        string        `json:"date"`
	AmountMinor int64         `json:"amountMinor"`
	PaidMinor   int64         `json:"paidMinor"`
	Status      string        `json:"status"`
}

func (s GoalSchedule) validate() error {
	switch s.Mode {
	case "monthly":
		if len(s.Days) == 0 || len(s.Days) > 31 {
			return invalid("Выберите дни месяца.")
		}
		for day, amount := range s.Days {
			if day < 1 || day > 31 || amount <= 0 || amount > maxMoney {
				return invalid("Некорректный день или сумма взноса.")
			}
		}
	case "daily", "weekly":
		if s.AmountMinor <= 0 || s.AmountMinor > maxMoney {
			return invalid("Укажите положительную сумму взноса.")
		}
		if s.Mode == "weekly" && (s.Weekday < 0 || s.Weekday > 6) {
			return invalid("Выберите день недели.")
		}
	default:
		return invalid("Неизвестный режим расписания.")
	}
	return nil
}

func (s GoalSchedule) amount(date time.Time) int64 {
	switch s.Mode {
	case "monthly":
		return s.Days[date.Day()]
	case "daily":
		return s.AmountMinor
	case "weekly":
		if int(date.Weekday()) == s.Weekday {
			return s.AmountMinor
		}
	}
	return 0
}

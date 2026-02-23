package controllers

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func setCondition(conditions *[]metav1.Condition, ctype string, status metav1.ConditionStatus, reason, msg string, generation int64) {
	if conditions == nil {
		return
	}
	now := metav1.Now()
	for i := range *conditions {
		if (*conditions)[i].Type == ctype {
			(*conditions)[i].Status = status
			(*conditions)[i].Reason = reason
			(*conditions)[i].Message = msg
			(*conditions)[i].ObservedGeneration = generation
			(*conditions)[i].LastTransitionTime = now
			return
		}
	}
	*conditions = append(*conditions, metav1.Condition{
		Type:               ctype,
		Status:             status,
		Reason:             reason,
		Message:            msg,
		ObservedGeneration: generation,
		LastTransitionTime: now,
	})
}

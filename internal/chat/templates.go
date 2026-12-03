package chat

import (
	"fmt"
	"strings"
	"time"

	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/internal/intent"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/shopspring/decimal"
)

// Deterministic button/list ids. They are resolved before the model runs, so a
// tap never depends on an LLM round-trip.
const (
	btnMenuSend   = "menu:new"
	btnMenuRate   = "menu:rate"
	btnMenuStatus = "menu:status"

	btnDirectionGH = "dir:" + intent.DirectionGHToCI
	btnDirectionCI = "dir:" + intent.DirectionCIToGH

	btnConfirm = "confirm:yes"
	btnCancel  = "confirm:no"

	btnPayoutPrefix = "payout:"
)

func outbound(body string, buttons ...queue.OutboundButton) queue.OutboundMessage {
	return queue.OutboundMessage{Body: body, Buttons: buttons}
}

func button(id, title string) queue.OutboundButton {
	return queue.OutboundButton{ID: id, Title: title}
}

func msgGreeting(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Bienvenue sur KupaPay 👋\nJe peux consulter le taux du jour, préparer un devis ou suivre un transfert.\nQue souhaitez-vous faire ?",
			button(btnMenuSend, "Envoyer"),
			button(btnMenuRate, "Taux du jour"),
			button(btnMenuStatus, "Suivi"),
		)
	}
	return outbound("Welcome to KupaPay 👋\nI can check today's rate, create a transfer quote, or track a transfer.\nWhat would you like to do?",
		button(btnMenuSend, "Send money"),
		button(btnMenuRate, "Today's rate"),
		button(btnMenuStatus, "Track transfer"),
	)
}

func msgAskDirection(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Dans quel sens envoyez-vous l'argent ?",
			button(btnDirectionGH, "Ghana → CI"),
			button(btnDirectionCI, "CI → Ghana"),
		)
	}
	return outbound("Which way are you sending money?",
		button(btnDirectionGH, "Ghana → CI"),
		button(btnDirectionCI, "CI → Ghana"),
	)
}

func msgAskAmount(lang, direction string) queue.OutboundMessage {
	currency := sourceCurrency(direction)
	if lang == "fr" {
		return outbound(fmt.Sprintf("Combien souhaitez-vous envoyer (%s) ?", currency))
	}
	return outbound(fmt.Sprintf("How much would you like to send? Reply with the amount in %s.", currency))
}

func msgAskPayout(lang string) queue.OutboundMessage {
	rows := []queue.OutboundButton{
		button(btnPayoutPrefix+intent.PayoutMTNMoMo, "MTN MoMo"),
		button(btnPayoutPrefix+intent.PayoutOrangeMoney, "Orange Money"),
		button(btnPayoutPrefix+intent.PayoutWave, "Wave"),
		button(btnPayoutPrefix+intent.PayoutMoovMoney, "Moov Money"),
		button(btnPayoutPrefix+intent.PayoutBankTransfer, "Bank transfer"),
	}
	title := "Payout method"
	body := "How should the recipient receive the money?"
	if lang == "fr" {
		title = "Mode de paiement"
		body = "Comment le destinataire doit-il recevoir l'argent ?"
	}
	return queue.OutboundMessage{
		Body:     body,
		Sections: []queue.OutboundSection{{Title: title, Rows: rows}},
	}
}

func msgAskBeneficiary(lang string, missingName, missingPhone bool) queue.OutboundMessage {
	switch {
	case missingName && missingPhone:
		if lang == "fr" {
			return outbound("Qui reçoit l'argent ? Envoyez le nom complet et le numéro mobile du destinataire.")
		}
		return outbound("Who is receiving the money? Send the recipient's full name and mobile number.")
	case missingPhone:
		if lang == "fr" {
			return outbound("Quel est le numéro mobile du destinataire ?")
		}
		return outbound("What is the recipient's mobile number?")
	default:
		if lang == "fr" {
			return outbound("Quel est le nom complet du destinataire ?")
		}
		return outbound("What is the recipient's full name?")
	}
}

func msgOffer(lang string, offer *coreapi.Offer) queue.OutboundMessage {
	if lang == "fr" {
		return outbound(fmt.Sprintf(`Devis %s → %s
Vous envoyez : %s %s
Taux : 1 %s = %s %s
Frais : %s %s
Total à payer : %s %s
Le destinataire reçoit : %s %s
Mode : %s
Valable jusqu'à %s UTC.`,
			offer.SourceCurrency, offer.DestinationCurrency,
			amount(offer.SourceAmount), offer.SourceCurrency,
			offer.SourceCurrency, rateString(offer.ExchangeRate), offer.DestinationCurrency,
			amount(offer.TransferFee), offer.FeeCurrency,
			amount(offer.TotalPayable), offer.FeeCurrency,
			amount(offer.DestinationAmount), offer.DestinationCurrency,
			payoutLabel(offer.PayoutMethod),
			offer.ExpiresAt.UTC().Format("15:04"),
		),
			button(btnConfirm, "Confirmer"),
			button(btnCancel, "Annuler"),
		)
	}

	return outbound(fmt.Sprintf(`Quote %s → %s
You send: %s %s
Rate: 1 %s = %s %s
Fee: %s %s
Total to pay: %s %s
Recipient gets: %s %s
Payout: %s
Valid until %s UTC.`,
		offer.SourceCurrency, offer.DestinationCurrency,
		amount(offer.SourceAmount), offer.SourceCurrency,
		offer.SourceCurrency, rateString(offer.ExchangeRate), offer.DestinationCurrency,
		amount(offer.TransferFee), offer.FeeCurrency,
		amount(offer.TotalPayable), offer.FeeCurrency,
		amount(offer.DestinationAmount), offer.DestinationCurrency,
		payoutLabel(offer.PayoutMethod),
		offer.ExpiresAt.UTC().Format("15:04"),
	),
		button(btnConfirm, "Confirm"),
		button(btnCancel, "Cancel"),
	)
}

func msgPayment(lang string, transfer *coreapi.Transfer) queue.OutboundMessage {
	instructions := transfer.PaymentInstructions
	if instructions == nil {
		if lang == "fr" {
			return outbound("Transfert " + transfer.Reference + " créé. Les instructions de paiement arrivent.")
		}
		return outbound("Transfer " + transfer.Reference + " created. Payment instructions will follow.")
	}

	if lang == "fr" {
		return outbound(fmt.Sprintf(`Transfert %s créé.
Payez %s %s à :
Bénéficiaire : %s
Numéro de compte : %s
Canal : %s
Référence : %s

Une fois payé, répondez STATUT pour vérifier.`,
			transfer.Reference,
			amount(instructions.Amount), instructions.Currency,
			instructions.AccountName,
			instructions.AccountNumber,
			instructions.Channel,
			instructions.Reference,
		))
	}

	return outbound(fmt.Sprintf(`Transfer %s created.
Pay %s %s to:
Account name: %s
Account number: %s
Channel: %s
Reference: %s

Once paid, reply STATUS to check the transfer.`,
		transfer.Reference,
		amount(instructions.Amount), instructions.Currency,
		instructions.AccountName,
		instructions.AccountNumber,
		instructions.Channel,
		instructions.Reference,
	))
}

func msgStatus(lang string, transfer *coreapi.Transfer) queue.OutboundMessage {
	if lang == "fr" {
		return outbound(fmt.Sprintf(`Transfert %s
Statut : %s
Vous envoyez : %s %s
Le destinataire reçoit : %s %s`,
			transfer.Reference,
			statusLabel(lang, transfer.Status),
			amount(transfer.SourceAmount), transfer.SourceCurrency,
			amount(transfer.DestinationAmount), transfer.DestinationCurrency,
		))
	}

	return outbound(fmt.Sprintf(`Transfer %s
Status: %s
You send: %s %s
Recipient gets: %s %s`,
		transfer.Reference,
		statusLabel(lang, transfer.Status),
		amount(transfer.SourceAmount), transfer.SourceCurrency,
		amount(transfer.DestinationAmount), transfer.DestinationCurrency,
	))
}

func msgRate(lang string, quote *coreapi.Rate, direction string) queue.OutboundMessage {
	base := quote.Base
	if base == "" {
		base = sourceCurrency(direction)
	}
	destination := quote.Quote
	if destination == "" {
		destination = destinationCurrency(direction)
	}
	asOf := quote.AsOf.UTC().Format("15:04")
	if quote.AsOf.IsZero() {
		asOf = time.Now().UTC().Format("15:04")
	}

	if lang == "fr" {
		return outbound(fmt.Sprintf("Taux du jour : 1 %s = %s %s\nMis à jour à %s UTC.",
			base, rateString(quote.Rate), destination, asOf))
	}
	return outbound(fmt.Sprintf("Today's rate: 1 %s = %s %s\nUpdated %s UTC.",
		base, rateString(quote.Rate), destination, asOf))
}

func msgAskReference(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Envoyez la référence du transfert (par exemple KPT-123).")
	}
	return outbound("Send the transfer reference (for example KPT-123).")
}

func msgReferenceUnknown(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je ne trouve pas cette référence. Vérifiez-la et réessayez.")
	}
	return outbound("I couldn't find that transfer reference. Please check it and try again.")
}

func msgUnavailable(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je n'arrive pas à joindre KupaPay pour le moment. Réessayez dans un instant.")
	}
	return outbound("I couldn't reach KupaPay just now. Please try again in a moment.")
}

func msgClarify(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je n'ai pas bien compris. Je peux consulter le taux, préparer un devis ou suivre un transfert.",
			button(btnMenuSend, "Envoyer"),
			button(btnMenuRate, "Taux du jour"),
			button(btnMenuStatus, "Suivi"),
		)
	}
	return outbound("I didn't quite get that. I can check the rate, prepare a quote, or track a transfer.",
		button(btnMenuSend, "Send money"),
		button(btnMenuRate, "Today's rate"),
		button(btnMenuStatus, "Track transfer"),
	)
}

func msgCancel(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Annulé. Rien n'a été envoyé. Écrivez-moi quand vous voulez.")
	}
	return outbound("Cancelled. Nothing has been sent. Message me whenever you're ready.")
}

func msgHandoff(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je vous mets en relation avec un agent KupaPay. Quelqu'un répondra ici très bientôt.")
	}
	return outbound("I'm connecting you with a KupaPay agent. Someone will reply here shortly.")
}

func msgOutOfScope(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je peux aider avec les taux, les devis, les transferts et leur suivi. Que souhaitez-vous faire ?")
	}
	return outbound("I can help with rates, quotes, transfers and transfer status. What would you like to do?")
}

func msgWaitingPayment(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je n'ai pas encore vu votre paiement. Répondez STATUT pour vérifier, ou ANNULEZ pour arrêter.")
	}
	return outbound("I haven't seen your payment yet. Reply STATUS to check the transfer, or CANCEL to stop.")
}

func msgStaleOffer(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Ce devis a expiré. Envoyons-en un nouveau : quel montant souhaitez-vous envoyer ?")
	}
	return outbound("That quote has expired. Let's create a new one: how much would you like to send?")
}

func msgConfirmAgain(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Répondez OUI pour confirmer ce devis, ou NON pour annuler.")
	}
	return outbound("Reply YES to confirm this quote, or NO to cancel.")
}

func msgAmountInvalid(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Ce montant n'est pas valide. Envoyez un montant positif, par exemple 500.")
	}
	return outbound("That amount isn't valid. Send a positive number, for example 500.")
}

func msgLiquidity(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Nous ne pouvons pas couvrir ce montant pour le moment. Essayez un montant plus petit.")
	}
	return outbound("We can't cover that amount right now. Please try a smaller amount.")
}

func amount(value decimal.Decimal) string {
	return value.StringFixed(2)
}

func rateString(value decimal.Decimal) string {
	return value.StringFixed(4)
}

func payoutLabel(method *string) string {
	if method == nil || strings.TrimSpace(*method) == "" {
		return "—"
	}
	switch *method {
	case intent.PayoutMTNMoMo:
		return "MTN MoMo"
	case intent.PayoutOrangeMoney:
		return "Orange Money"
	case intent.PayoutWave:
		return "Wave"
	case intent.PayoutMoovMoney:
		return "Moov Money"
	case intent.PayoutBankTransfer:
		return "Bank transfer"
	default:
		return *method
	}
}

func statusLabel(lang, status string) string {
	if lang == "fr" {
		switch status {
		case coreapi.TransferAwaitingPayment:
			return "en attente de paiement"
		case coreapi.TransferPaymentReceived:
			return "paiement reçu"
		case coreapi.TransferProcessing, coreapi.TransferPayoutProcessing:
			return "en cours de traitement"
		case coreapi.TransferCompleted:
			return "terminé"
		case coreapi.TransferFailed:
			return "échoué"
		case coreapi.TransferCancelled:
			return "annulé"
		case coreapi.TransferRefunded:
			return "remboursé"
		default:
			return status
		}
	}

	switch status {
	case coreapi.TransferAwaitingPayment:
		return "awaiting payment"
	case coreapi.TransferPaymentReceived:
		return "payment received"
	case coreapi.TransferProcessing, coreapi.TransferPayoutProcessing:
		return "processing"
	case coreapi.TransferCompleted:
		return "completed"
	case coreapi.TransferFailed:
		return "failed"
	case coreapi.TransferCancelled:
		return "cancelled"
	case coreapi.TransferRefunded:
		return "refunded"
	default:
		return status
	}
}

func stepForStatus(status string) string {
	switch status {
	case coreapi.TransferAwaitingPayment:
		return StepAwaitingPayment
	case coreapi.TransferCompleted:
		return StepCompleted
	case coreapi.TransferFailed:
		return StepFailed
	case coreapi.TransferRefunded:
		return StepRefunded
	default:
		return StepProcessing
	}
}

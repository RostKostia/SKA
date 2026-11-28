package httpapi_test

import (
	"strings"
	"testing"
)

type campaignReply struct {
	Campaign struct {
		ID        string `json:"id"`
		InvoiceID string `json:"invoice_id"`
	} `json:"campaign"`
	Created bool `json:"created"`
}

type campaignChatReply struct {
	Messages []struct {
		Role string `json:"role"`
		Text string `json:"text"`
		Card struct {
			Type      string `json:"type"`
			InvoiceID string `json:"invoice_id"`
		} `json:"card"`
	} `json:"messages"`
}

func (c campaignChatReply) has(text string) bool {
	for _, m := range c.Messages {
		if strings.Contains(m.Text, text) {
			return true
		}
	}
	return false
}

func openInvoiceIDs(t *testing.T, b *browser, n int) []string {
	t.Helper()
	var list struct {
		Invoices []struct {
			ID            string `json:"id"`
			DisplayStatus string `json:"display_status"`
		} `json:"invoices"`
	}
	b.call("GET", "/api/invoices?direction=receivable", nil, 200, &list)
	var ids []string
	for _, i := range list.Invoices {
		if i.DisplayStatus == "unpaid" || i.DisplayStatus == "overdue" {
			ids = append(ids, i.ID)
		}
	}
	if len(ids) < n {
		t.Fatalf("the demo has %d open receivables, need %d", len(ids), n)
	}
	return ids[:n]
}

func TestEachCampaignHasItsOwnChat(t *testing.T) {
	b, _, db := newDevServer(t)
	ids := openInvoiceIDs(t, b, 2)

	var one, two, again campaignReply
	b.call("POST", "/api/invoices/"+ids[0]+"/campaign", nil, 200, &one)
	b.call("POST", "/api/invoices/"+ids[1]+"/campaign", nil, 200, &two)
	if !one.Created || !two.Created || one.Campaign.ID == "" || one.Campaign.ID == two.Campaign.ID {
		t.Fatalf("two invoices should get two campaigns: %+v %+v", one, two)
	}
	b.call("POST", "/api/invoices/"+ids[0]+"/campaign", nil, 200, &again)
	if again.Created || again.Campaign.ID != one.Campaign.ID {
		t.Fatalf("reopening the same invoice must give the same campaign: %+v vs %+v", again, one)
	}

	// Each chat starts with a note about its own invoice, and messages stay in the chat they were sent to.
	var chatOne, chatTwo campaignChatReply
	b.call("POST", "/api/campaigns/"+one.Campaign.ID+"/chat", map[string]string{"text": "Who owes me?"}, 200, nil)
	b.call("GET", "/api/campaigns/"+one.Campaign.ID+"/chat", nil, 200, &chatOne)
	b.call("GET", "/api/campaigns/"+two.Campaign.ID+"/chat", nil, 200, &chatTwo)
	if !chatOne.has("Who owes me?") || chatTwo.has("Who owes me?") {
		t.Errorf("chats share messages:\none: %+v\ntwo: %+v", chatOne.Messages, chatTwo.Messages)
	}
	if len(chatTwo.Messages) == 0 {
		t.Error("a new campaign's chat should open with a note about its invoice")
	}

	// Reopening shows the history.
	b.call("POST", "/api/invoices/"+ids[0]+"/campaign", nil, 200, &again)
	b.call("GET", "/api/campaigns/"+again.Campaign.ID+"/chat", nil, 200, &chatOne)
	if !chatOne.has("Who owes me?") {
		t.Error("reopening the campaign lost its history")
	}

	// The database enforces one chat per campaign and one campaign per invoice.
	if _, err := db.Exec(`INSERT INTO campaign_chats (campaign_id) VALUES ($1)`, one.Campaign.ID); err == nil {
		t.Error("a second chat for the same campaign was accepted")
	}
	if _, err := db.Exec(`INSERT INTO campaigns (invoice_id) VALUES ($1)`, ids[0]); err == nil {
		t.Error("a second campaign for the same invoice was accepted")
	}
	var orphans int
	_ = db.QueryRow(`SELECT count(*) FROM chat_messages WHERE campaign_id IS NOT NULL AND campaign_id NOT IN (SELECT campaign_id FROM campaign_chats)`).Scan(&orphans)
	if orphans != 0 {
		t.Error("messages without a chat")
	}
}

func TestRemindInsideACampaignRemindsThatInvoice(t *testing.T) {
	b, _, _ := newDevServer(t)
	ids := openInvoiceIDs(t, b, 2)
	var camp campaignReply
	b.call("POST", "/api/invoices/"+ids[1]+"/campaign", nil, 200, &camp)
	var reply campaignChatReply
	b.call("POST", "/api/campaigns/"+camp.Campaign.ID+"/chat", map[string]string{"text": "Remind now"}, 200, &reply)
	found := false
	for _, m := range reply.Messages {
		if m.Card.Type == "reminder" && m.Card.InvoiceID == ids[1] {
			found = true
		}
	}
	if !found {
		t.Errorf("\"Remind now\" in a campaign should remind its invoice: %+v", reply.Messages)
	}
}

func TestThereIsNoChatThatListsEverything(t *testing.T) {
	b, _, _ := newDevServer(t)
	errCode(t, b, "GET", "/api/chat", nil, 404)
	errCode(t, b, "POST", "/api/chat", map[string]string{"text": "hi"}, 404)

	ids := openInvoiceIDs(t, b, 1)
	if code := errCode(t, b, "GET", "/api/campaigns/00000000-0000-0000-0000-000000000000/chat", nil, 404); code != "not_found" {
		t.Errorf("unknown campaign: %q", code)
	}
	if code := errCode(t, b, "POST", "/api/campaigns/not-an-id/chat", map[string]string{"text": "hi"}, 404); code != "not_found" {
		t.Errorf("malformed campaign id: %q", code)
	}
	// An empty message is still refused.
	var camp campaignReply
	b.call("POST", "/api/invoices/"+ids[0]+"/campaign", nil, 200, &camp)
	if code := errCode(t, b, "POST", "/api/campaigns/"+camp.Campaign.ID+"/chat", map[string]string{"text": "   "}, 400); code != "empty" {
		t.Errorf("empty message: %q", code)
	}
}

func TestOnlyAReceivableGetsACampaign(t *testing.T) {
	b, _, db := newDevServer(t)
	var payable string
	if err := db.QueryRow(`SELECT id::text FROM invoices WHERE direction = 'payable' LIMIT 1`).Scan(&payable); err != nil {
		t.Fatal(err)
	}
	if code := errCode(t, b, "POST", "/api/invoices/"+payable+"/campaign", nil, 409); code != "not_receivable" {
		t.Errorf("a bill you owe: %q", code)
	}
	if code := errCode(t, b, "POST", "/api/invoices/00000000-0000-0000-0000-000000000000/campaign", nil, 404); code != "not_found" {
		t.Errorf("unknown invoice: %q", code)
	}
}

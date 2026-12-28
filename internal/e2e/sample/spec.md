# Apagar um gasto

Objetivo: tirar da lista um gasto registrado por engano, para que o total fique certo.

Para o usuário: cada gasto da lista agora pode ser apagado, e o total se ajusta na hora.

## Histórias

- US-01: Como pessoa que anota gastos, quero apagar um gasto, para que o total não conte o que não gastei.

## Restrições

- CON-01: Apagar não pede confirmação e não pode ser desfeito.
- CON-02: Podem existir gastos com a mesma descrição e o mesmo valor. Apagar um não apaga o outro.
- CON-03: Gastos registrados antes desta feature também podem ser apagados.

## Critérios de aceite

- AC-01 (US-01, funcional): Cada gasto da lista tem um botão "Apagar". Com Pão 7,50 e Leite 5,00, registrados nessa ordem, apagar o Pão deixa a lista só com "Leite: R$ 5,00" e mostra "Total: R$ 5,00". Ao abrir o app de novo, continua assim.
- AC-02 (US-01, funcional): Apagar um gasto que já não existe, por exemplo porque a página estava aberta em duas abas, responde 422 com a mensagem "este gasto não existe mais", e nenhum outro gasto muda. Isso vale mesmo que outro gasto tenha sido registrado ou apagado depois que a página foi aberta.

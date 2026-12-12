UPDATE playbooks pb SET intro_md = o.intro_md
FROM cant_pay_rent_old_intros o
WHERE o.playbook_id = pb.id AND pb.intro_md = '';
DROP TABLE cant_pay_rent_old_intros;
